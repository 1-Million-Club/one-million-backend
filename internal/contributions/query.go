package contributions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

const selectContribution = `SELECT id, type, amount_minor, contribution_date, institution, reference, note,
	status, source, created_at, status_changed_at FROM contribution`

func scanContribution(r pgx.Row) (Contribution, error) {
	var c Contribution
	var inst, ref, note *string
	if err := r.Scan(&c.ID, &c.Type, &c.AmountMinor, &c.Date, &inst, &ref, &note,
		&c.Status, &c.Source, &c.CreatedAt, &c.StatusChangedAt); err != nil {
		return Contribution{}, err
	}
	c.Institution, c.Reference, c.Note = deref(inst), deref(ref), deref(note)
	return c, nil
}

// Get returns one of the member's contributions.
func (s *Service) Get(ctx context.Context, memberID, id string) (Contribution, error) {
	c, err := scanContribution(s.db.QueryRow(ctx, selectContribution+` WHERE id = $1 AND member_id = $2`, id, memberID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Contribution{}, ErrNotFound
	}
	if err != nil {
		return Contribution{}, err
	}
	list := []Contribution{c}
	if err := s.decorate(ctx, list); err != nil {
		return Contribution{}, err
	}
	c = list[0]
	if c.Status == statusApproved {
		if c.Impact, err = s.boards.Impact(ctx, memberID, c.Date, c.AmountMinor); err != nil {
			return Contribution{}, err
		}
	}
	return c, nil
}

// decorate adds current files, rejection reasons and reviewer fixes, in three queries
// for the whole page.
func (s *Service) decorate(ctx context.Context, list []Contribution) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	at := map[string]int{}
	for i := range list {
		ids[i], at[list[i].ID] = list[i].ID, i
		list[i].Evidence = []Evidence{}
	}

	rows, err := s.db.Query(ctx,
		`SELECT l.contribution_id, e.id, e.mime_type, e.size_bytes, e.deleted_at IS NULL AND e.uploaded_at IS NOT NULL
		 FROM contribution_evidence_link l JOIN evidence e ON e.id = l.evidence_id
		 WHERE l.contribution_id = ANY($1::uuid[]) AND l.is_current
		 ORDER BY l.attached_at, e.id`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid string
		var e Evidence
		if err := rows.Scan(&cid, &e.ID, &e.MimeType, &e.SizeBytes, &e.Available); err != nil {
			rows.Close()
			return err
		}
		list[at[cid]].Evidence = append(list[at[cid]].Evidence, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.db.Query(ctx,
		`SELECT DISTINCT ON (r.contribution_id) r.contribution_id, r.reason_code, r.reason_label, r.reason_note, r.decided_at
		 FROM review r JOIN contribution c ON c.id = r.contribution_id
		 WHERE r.contribution_id = ANY($1::uuid[]) AND c.status = 'rejected' AND r.decision = 'rejected'
		 ORDER BY r.contribution_id, r.round DESC`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid string
		var label, note *string
		var rej Rejection
		if err := rows.Scan(&cid, &rej.Code, &label, &note, &rej.RejectedAt); err != nil {
			return err
		}
		rej.Label, rej.Note = deref(label), deref(note)
		list[at[cid]].Rejection = &rej
	}
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = s.db.Query(ctx,
		`SELECT v.contribution_id, ARRAY(SELECT k FROM jsonb_object_keys(v.changes) k ORDER BY k), v.reason_note
		 FROM contribution_revision v JOIN contribution c ON c.id = v.contribution_id
		 WHERE v.contribution_id = ANY($1::uuid[]) AND v.kind = 'typo_fixed' AND c.status = 'approved'`, ids)
	if err != nil {
		return err
	}
	var (
		cid    string
		fields []string
		reason *string
	)
	_, err = pgx.ForEachRow(rows, []any{&cid, &fields, &reason}, func() error {
		fix := &ReviewerFix{Reason: deref(reason)}
		for _, f := range fields {
			if f == "amountMinor" {
				f = "amount" // the field's name in the API
			}
			fix.Fields = append(fix.Fields, f)
		}
		list[at[cid]].Fix = fix
		return nil
	})
	return err
}

// Filter narrows the history.
type Filter struct {
	From, To time.Time // zero for no bound
	Type     string
	Status   string
	Sort     string // date_desc (default), date_asc, amount_desc, amount_asc
	Cursor   string
	Limit    int
}

type cursor struct {
	Sort  string `json:"s"`
	Value string `json:"v"`
	ID    string `json:"id"`
}

var errBadCursor = httpx.Validation("That cursor isn't valid for this list", httpx.FieldError{Field: "cursor", Code: "invalid"})

// Page is one page of history.
type Page struct {
	Items      []Contribution
	NextCursor string
}

// List pages through the member's history. Paging is by key, so entries
// added meanwhile don't shift the pages.
func (s *Service) List(ctx context.Context, memberID string, f Filter) (Page, error) {
	if f.Sort == "" {
		f.Sort = "date_desc"
	}
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	const byDate, byAmount, asc = "contribution_date", "amount_minor", "ASC"
	col, dir := byDate, "DESC"
	switch f.Sort {
	case "date_desc":
	case "date_asc":
		dir = asc
	case "amount_desc":
		col = byAmount
	case "amount_asc":
		col, dir = byAmount, asc
	default:
		return Page{}, httpx.Validation("Unknown sort", httpx.FieldError{Field: "sort", Code: codeNotAllowed})
	}

	where := []string{"member_id = $1"}
	args := []any{memberID}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", "$"+strconv.Itoa(len(args))))
	}
	if !f.From.IsZero() {
		add("contribution_date >= ?", f.From)
	}
	if !f.To.IsZero() {
		add("contribution_date <= ?", f.To)
	}
	if f.Type != "" {
		add("type = ?", f.Type)
	}
	if f.Status != "" {
		add("status = ?", f.Status)
	}
	if f.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(f.Cursor)
		var c cursor
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Sort != f.Sort || c.ID == "" {
			return Page{}, errBadCursor
		}
		var v any
		if col == byAmount {
			n, err := strconv.ParseInt(c.Value, 10, 64)
			if err != nil {
				return Page{}, errBadCursor
			}
			v = n
		} else {
			d, err := time.Parse(dateLayout, c.Value)
			if err != nil {
				return Page{}, errBadCursor
			}
			v = d
		}
		op := "<"
		if dir == asc {
			op = ">"
		}
		args = append(args, v, c.ID)
		where = append(where, fmt.Sprintf("(%s, id) %s ($%d, $%d::uuid)", col, op, len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	// col, dir and op come from the switch above, never from the request.
	q := fmt.Sprintf("%s WHERE %s ORDER BY %s %s, id %s LIMIT $%d",
		selectContribution, strings.Join(where, " AND "), col, dir, dir, len(args))

	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return Page{}, err
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Contribution, error) { return scanContribution(r) })
	if err != nil {
		return Page{}, err
	}

	var page Page
	if len(items) > f.Limit {
		items = items[:f.Limit]
		last := items[len(items)-1]
		v := last.Date.Format(dateLayout)
		if col == byAmount {
			v = strconv.FormatInt(last.AmountMinor, 10)
		}
		b, _ := json.Marshal(cursor{Sort: f.Sort, Value: v, ID: last.ID})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(b)
	}
	if err := s.decorate(ctx, items); err != nil {
		return Page{}, err
	}
	page.Items = items
	return page, nil
}

// knownInstitutions seeds suggestions before members have typed many.
var knownInstitutions = []string{
	"Absa Bank Ghana", "Access Bank Ghana", "Agricultural Development Bank", "CalBank", "Consolidated Bank Ghana",
	"Databank", "Ecobank Ghana", "Fidelity Bank Ghana", "First Atlantic Bank", "First National Bank Ghana",
	"GCB Bank", "Ghana Stock Exchange", "Guaranty Trust Bank Ghana", "IC Securities", "MTN MoMo",
	"National Investment Bank", "OmniBSIC Bank", "Petra Trust", "Prudential Bank", "Republic Bank Ghana",
	"Société Générale Ghana", "Stanbic Bank Ghana", "Standard Chartered Ghana", "Telecel Cash",
	"Treasury bill (Bank of Ghana)", "United Bank for Africa Ghana", "Universal Merchant Bank", "Zenith Bank Ghana",
}

// Institutions suggests names for the institution field: the member's own
// past entries first, then the known list.
func (s *Service) Institutions(ctx context.Context, memberID, q string) ([]string, error) {
	q = strings.TrimSpace(q)
	rows, err := s.db.Query(ctx,
		`SELECT institution FROM contribution
		 WHERE member_id = $1 AND institution IS NOT NULL AND ($2 = '' OR institution ILIKE '%' || $2 || '%')
		 GROUP BY institution ORDER BY max(created_at) DESC LIMIT 10`, memberID, escapeLike(q))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	lower := strings.ToLower(q)
	for _, name := range knownInstitutions {
		if len(out) >= 10 {
			break
		}
		if strings.Contains(strings.ToLower(name), lower) && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, name) }) {
			out = append(out, name)
		}
	}
	return out, nil
}

// escapeLike stops % and _ in the search acting as wildcards.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
