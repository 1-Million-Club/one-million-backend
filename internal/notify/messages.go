package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/members"
)

const (
	nudgeDay  = 25
	nudgeHour = 9 // 09:00 in Accra
	dayMonth  = "2 January"
)

// Approved tells a member their entry was verified.
func Approved(memberID, contributionID string, date time.Time) Message {
	return Message{
		MemberID: memberID, Type: TypeApproved, ContributionID: contributionID, Title: "Contribution verified",
		Body: fmt.Sprintf("Your contribution from %s is verified and counts on the leaderboard.", date.Format(dayMonth)),
	}
}

// Rejected tells a member what to fix. The reviewer's note stays in the
// app: it's free text, and this shows on a lock screen.
func Rejected(memberID, contributionID string, date time.Time, reason string) Message {
	return Message{
		MemberID: memberID, Type: TypeRejected, ContributionID: contributionID, Title: "Your contribution needs a fix",
		Body: fmt.Sprintf("%s. Open your entry from %s to fix it and send it again.", reason, date.Format(dayMonth)),
	}
}

// BoardFinal tells a member where they finished.
func BoardFinal(memberID string, month time.Time, rank int, medal string) Message {
	name := month.Format("January")
	m := Message{
		MemberID: memberID, Type: TypeBoard, Month: month, Title: "The " + name + " board is final",
		Body: fmt.Sprintf("You finished #%d in %s.", rank, name),
	}
	if medal != "" {
		m.Body = fmt.Sprintf("You won %s in %s.", medal, name)
	}
	return m
}

// Nudge reminds active members who have nothing logged this month. It does
// something only on the 25th from 09:00, and once per member a month, so
// it's safe to run at any time. Members who switched it off get no message.
func (s *Service) Nudge(ctx context.Context) (int, error) {
	now := s.now().In(members.Accra)
	if now.Day() != nudgeDay || now.Hour() < nudgeHour {
		return 0, nil
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	n := 0
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT m.id FROM member m
			 JOIN membership_period p ON p.member_id = m.id AND p.status = 'active'
			 JOIN cohort c ON c.id = p.cohort_id AND c.year = $1
			 WHERE m.claimed_at IS NOT NULL AND m.erased_at IS NULL
			   AND NOT EXISTS (SELECT 1 FROM contribution x WHERE x.member_id = m.id AND x.status IN ('recorded', 'pending', 'approved')
			                   AND x.contribution_date >= $2 AND x.contribution_date < $3)
			   AND NOT EXISTS (SELECT 1 FROM notification_preference f
			                   WHERE f.member_id = m.id AND f.type = 'monthly_nudge' AND NOT f.enabled)`,
			month.Year(), month, month.AddDate(0, 1, 0))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		messages := make([]Message, len(ids))
		for i, id := range ids {
			messages[i] = Message{
				MemberID: id, Type: TypeNudge, Title: "Nothing logged for " + month.Format("January") + " yet",
				Body: "Add this month's savings or investment to keep your streak going.",
			}
		}
		n, err = s.Create(ctx, tx, messages...)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("notify: nudging: %w", err)
	}
	return n, nil
}
