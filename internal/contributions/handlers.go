package contributions

import (
	"context"
	"encoding/hex"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/1-Million-Club/one-million-backend/internal/api/appapi"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// Handlers serve contributions, evidence and institutions in api/app.yaml.
type Handlers struct{ svc *Service }

// NewHandlers wraps a Service.
func NewHandlers(svc *Service) *Handlers { return &Handlers{svc: svc} }

func memberID(ctx context.Context) (string, error) {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok || p.Kind != identity.KindMember {
		return "", identity.ErrUnauthorized
	}
	return p.MemberID, nil
}

func ghs(minor int64) appapi.Money { return appapi.Money{AmountMinor: minor, Currency: appapi.GHS} }

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func ids(in *[]openapi_types.UUID) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(*in))
	for i, id := range *in {
		out[i] = id.String()
	}
	return out
}

func toAPI(c *Contribution) appapi.Contribution {
	out := appapi.Contribution{
		Id:               mustUUID(c.ID),
		Type:             appapi.ContributionType(c.Type),
		Amount:           ghs(c.AmountMinor),
		ContributionDate: openapi_types.Date{Time: c.Date},
		Institution:      optional(c.Institution),
		Reference:        optional(c.Reference),
		Note:             optional(c.Note),
		Status:           appapi.ContributionStatus(c.Status),
		Source:           appapi.ContributionSource(c.Source),
		Verified:         c.Status == statusApproved,
		CreatedAt:        c.CreatedAt,
		Evidence:         make([]appapi.EvidenceSummary, len(c.Evidence)),
	}
	changed := c.StatusChangedAt
	out.StatusChangedAt = &changed
	for i, e := range c.Evidence {
		out.Evidence[i] = appapi.EvidenceSummary{Id: mustUUID(e.ID), MimeType: e.MimeType, SizeBytes: e.SizeBytes, Available: e.Available}
	}
	if r := c.Rejection; r != nil {
		out.Rejection = &appapi.Rejection{
			ReasonCode:  appapi.RejectionReasonCode(r.Code),
			ReasonLabel: r.Label,
			Note:        optional(r.Note),
			RejectedAt:  r.RejectedAt,
		}
	}
	if f := c.Fix; f != nil {
		out.ReviewerCorrection = &appapi.ReviewerCorrection{Fields: f.Fields, Reason: f.Reason}
	}
	if i := c.Impact; i != nil {
		out.LeaderboardImpact = &appapi.LeaderboardImpact{Month: apiMonth(i.Month), RankBefore: i.Before, RankAfter: i.After}
		if i.Badge != "" {
			b := appapi.RankBadge(i.Badge)
			out.LeaderboardImpact.BadgeAfter = &b
		}
	}
	return out
}

// mustUUID parses ids that came from our own database.
func mustUUID(s string) openapi_types.UUID {
	var u openapi_types.UUID
	_ = u.UnmarshalText([]byte(s))
	return u
}

func optionalText(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ListContributions pages through the member's history.
func (h *Handlers) ListContributions(ctx context.Context, req appapi.ListContributionsRequestObject) (appapi.ListContributionsResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := Filter{Cursor: optionalText(p.Cursor)}
	if p.From != nil {
		f.From = p.From.Time
	}
	if p.To != nil {
		f.To = p.To.Time
	}
	if p.Type != nil {
		f.Type = string(*p.Type)
	}
	if p.Status != nil {
		f.Status = string(*p.Status)
	}
	if p.Sort != nil {
		f.Sort = string(*p.Sort)
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	page, err := h.svc.List(ctx, id, f)
	if err != nil {
		return nil, err
	}
	out := appapi.ListContributions200JSONResponse{Items: make([]appapi.Contribution, len(page.Items))}
	for i := range page.Items {
		out.Items[i] = toAPI(&page.Items[i])
	}
	if page.NextCursor != "" {
		out.NextCursor = &page.NextCursor
	}
	return out, nil
}

// CreateContribution records a contribution.
func (h *Handlers) CreateContribution(ctx context.Context, req appapi.CreateContributionRequestObject) (appapi.CreateContributionResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	sub := Submission{
		Fields: Fields{
			Type: string(b.Type), AmountMinor: b.Amount.AmountMinor, Date: b.ContributionDate.Time,
			Institution: optionalText(b.Institution), Reference: optionalText(b.Reference), Note: optionalText(b.Note),
		},
		EvidenceIDs: ids(b.EvidenceIds),
		DeviceOCR:   optionalText(b.DeviceOcrText),
	}
	c, err := h.svc.Create(ctx, id, req.Params.IdempotencyKey, sub)
	if err != nil {
		return nil, err
	}
	return appapi.CreateContribution201JSONResponse(toAPI(&c)), nil
}

// GetContribution returns one contribution.
func (h *Handlers) GetContribution(ctx context.Context, req appapi.GetContributionRequestObject) (appapi.GetContributionResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.Get(ctx, id, req.ContributionId.String())
	if err != nil {
		return nil, err
	}
	return appapi.GetContribution200JSONResponse(toAPI(&c)), nil
}

// UpdateContribution edits a recorded contribution.
func (h *Handlers) UpdateContribution(ctx context.Context, req appapi.UpdateContributionRequestObject) (appapi.UpdateContributionResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	var u Update
	if b.Type != nil {
		t := string(*b.Type)
		u.Type = &t
	}
	if b.Amount != nil {
		u.AmountMinor = &b.Amount.AmountMinor
	}
	if b.ContributionDate != nil {
		d := b.ContributionDate.Time
		u.Date = &d
	}
	u.Institution, u.Reference, u.Note = b.Institution, b.Reference, b.Note
	c, err := h.svc.Edit(ctx, id, req.ContributionId.String(), u)
	if err != nil {
		return nil, err
	}
	return appapi.UpdateContribution200JSONResponse(toAPI(&c)), nil
}

// AttachEvidence adds proof and sends the entry to review.
func (h *Handlers) AttachEvidence(ctx context.Context, req appapi.AttachEvidenceRequestObject) (appapi.AttachEvidenceResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.AttachEvidence(ctx, id, req.ContributionId.String(), ids(&req.Body.EvidenceIds), optionalText(req.Body.DeviceOcrText))
	if err != nil {
		return nil, err
	}
	return appapi.AttachEvidence200JSONResponse(toAPI(&c)), nil
}

// ResubmitContribution fixes a rejected entry and sends it back.
func (h *Handlers) ResubmitContribution(ctx context.Context, req appapi.ResubmitContributionRequestObject) (appapi.ResubmitContributionResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	sub := Submission{
		Fields: Fields{
			Type: string(b.Type), AmountMinor: b.Amount.AmountMinor, Date: b.ContributionDate.Time,
			Institution: optionalText(b.Institution), Reference: optionalText(b.Reference), Note: optionalText(b.Note),
		},
		EvidenceIDs: ids(b.EvidenceIds),
		DeviceOCR:   optionalText(b.DeviceOcrText),
	}
	c, err := h.svc.Resubmit(ctx, id, req.ContributionId.String(), sub)
	if err != nil {
		return nil, err
	}
	return appapi.ResubmitContribution200JSONResponse(toAPI(&c)), nil
}

// WithdrawContribution takes an entry out of every count.
func (h *Handlers) WithdrawContribution(ctx context.Context, req appapi.WithdrawContributionRequestObject) (appapi.WithdrawContributionResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.Withdraw(ctx, id, req.ContributionId.String())
	if err != nil {
		return nil, err
	}
	return appapi.WithdrawContribution200JSONResponse(toAPI(&c)), nil
}

// CreateUploadUrl returns a link to upload one proof file.
func (h *Handlers) CreateUploadUrl( //nolint:revive // name comes from the generated interface
	ctx context.Context, req appapi.CreateUploadUrlRequestObject) (appapi.CreateUploadUrlResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	sum, err := hex.DecodeString(req.Body.Sha256)
	if err != nil || len(sum) != 32 {
		return nil, httpx.Validation("sha256 must be 64 hex characters", httpx.FieldError{Field: "sha256", Code: "bad_format"})
	}
	if req.Body.SizeBytes <= 0 || req.Body.SizeBytes > maxFileBytes {
		return nil, httpx.Validation("Files can be up to 10 MB", httpx.FieldError{Field: "sizeBytes", Code: codeOutOfRange})
	}
	u, err := h.svc.CreateUpload(ctx, id, string(req.Body.MimeType), int64(req.Body.SizeBytes), sum)
	if err != nil {
		return nil, err
	}
	return appapi.CreateUploadUrl201JSONResponse{
		EvidenceId: mustUUID(u.EvidenceID),
		UploadUrl:  u.Link.URL,
		Method:     appapi.UploadUrlMethod(u.Link.Method),
		Headers:    u.Link.Headers,
		ExpiresAt:  u.Link.ExpiresAt.UTC().Truncate(time.Second),
	}, nil
}

// GetEvidenceViewUrl returns a short link to one of the member's files.
func (h *Handlers) GetEvidenceViewUrl( //nolint:revive // name comes from the generated interface
	ctx context.Context, req appapi.GetEvidenceViewUrlRequestObject) (appapi.GetEvidenceViewUrlResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	link, err := h.svc.ViewURL(ctx, id, req.EvidenceId.String())
	if err != nil {
		return nil, err
	}
	return appapi.GetEvidenceViewUrl200JSONResponse{Url: link.URL, ExpiresAt: link.ExpiresAt.UTC().Truncate(time.Second)}, nil
}

// ListInstitutions suggests names for the institution field.
func (h *Handlers) ListInstitutions(ctx context.Context, req appapi.ListInstitutionsRequestObject) (appapi.ListInstitutionsResponseObject, error) {
	id, err := memberID(ctx)
	if err != nil {
		return nil, err
	}
	items, err := h.svc.Institutions(ctx, id, optionalText(req.Params.Q))
	if err != nil {
		return nil, err
	}
	return appapi.ListInstitutions200JSONResponse{Items: items}, nil
}
