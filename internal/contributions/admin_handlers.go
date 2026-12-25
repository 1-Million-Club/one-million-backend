package contributions

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/api/adminapi"
)

// ReviewHandlers serve the review operations of api/admin.yaml.
type ReviewHandlers struct{ svc *Service }

// NewReviewHandlers wraps a Service.
func NewReviewHandlers(svc *Service) *ReviewHandlers { return &ReviewHandlers{svc: svc} }

func adminID(ctx context.Context) (string, error) {
	a, ok := adminauth.AdminFrom(ctx)
	if !ok {
		return "", adminauth.ErrUnauthorized
	}
	return a.ID, nil
}

func adminGHS(minor int64) adminapi.Money {
	return adminapi.Money{AmountMinor: minor, Currency: adminapi.GHS}
}

func toReviewItem(it *ReviewItem) adminapi.ReviewItem {
	out := adminapi.ReviewItem{
		ContributionId:   mustUUID(it.ContributionID),
		Round:            it.Round,
		SubmittedAt:      it.SubmittedAt,
		Member:           adminapi.ReviewMember{MemberCode: it.MemberCode, Name: it.MemberName, IntakeLabel: optional(it.IntakeLabel)},
		Type:             adminapi.ReviewItemType(it.Type),
		Amount:           adminGHS(it.AmountMinor),
		ContributionDate: openapi_types.Date{Time: it.Date},
		Institution:      optional(it.Institution),
		Reference:        optional(it.Reference),
		Note:             optional(it.Note),
		DeviceOcrText:    optional(it.DeviceOCR),
		Evidence:         make([]adminapi.EvidenceSummary, len(it.Files)),
		DuplicateFlags:   make([]adminapi.DuplicateFlag, len(it.Flags)),
	}
	for i, f := range it.Files {
		out.Evidence[i] = adminapi.EvidenceSummary{Id: mustUUID(f.ID), MimeType: f.MimeType, SizeBytes: f.SizeBytes}
	}
	for i, d := range it.Flags {
		out.DuplicateFlags[i] = adminapi.DuplicateFlag{
			MatchKind: adminapi.DuplicateFlagMatchKind(d.MatchKind), ResemblesContributionId: mustUUID(d.ContributionID),
			ResemblesStatus: d.Status, ResemblesAmount: adminGHS(d.AmountMinor), ResemblesDate: openapi_types.Date{Time: d.Date},
		}
	}
	return out
}

func toDecision(d Decision) adminapi.Decision {
	return adminapi.Decision{
		ContributionId: mustUUID(d.ContributionID), Status: adminapi.DecisionStatus(d.Status), DecidedAt: d.DecidedAt,
	}
}

// ListReviewQueue lists entries waiting for review.
func (h *ReviewHandlers) ListReviewQueue(ctx context.Context, req adminapi.ListReviewQueueRequestObject) (adminapi.ListReviewQueueResponseObject, error) {
	limit := 0
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	page, err := h.svc.Queue(ctx, deref(req.Params.Cursor), limit)
	if err != nil {
		return nil, err
	}
	out := adminapi.ListReviewQueue200JSONResponse{
		Items: make([]adminapi.ReviewItem, len(page.Items)), TotalWaiting: page.TotalWaiting, NextCursor: optional(page.NextCursor),
	}
	for i := range page.Items {
		out.Items[i] = toReviewItem(&page.Items[i])
	}
	return out, nil
}

// GetReviewItem returns one waiting entry with its earlier rounds.
func (h *ReviewHandlers) GetReviewItem(ctx context.Context, req adminapi.GetReviewItemRequestObject) (adminapi.GetReviewItemResponseObject, error) {
	it, err := h.svc.QueueItem(ctx, req.ContributionId.String())
	if err != nil {
		return nil, err
	}
	out := toReviewItem(&it)
	past := make([]adminapi.PastRound, len(it.Previous))
	for i, p := range it.Previous {
		past[i] = adminapi.PastRound{
			Round: p.Round, SubmittedAt: p.SubmittedAt, Decision: adminapi.PastRoundDecision(p.Decision),
			ReasonCode: optional(p.ReasonCode), Note: optional(p.Note), DecidedBy: optional(p.DecidedBy), DecidedAt: p.DecidedAt,
		}
	}
	out.PreviousRounds = &past
	return adminapi.GetReviewItem200JSONResponse(out), nil
}

// GetAdminEvidenceViewUrl returns a short link to a proof file.
func (h *ReviewHandlers) GetAdminEvidenceViewUrl( //nolint:revive // name comes from the generated interface
	ctx context.Context, req adminapi.GetAdminEvidenceViewUrlRequestObject) (adminapi.GetAdminEvidenceViewUrlResponseObject, error) {
	admin, err := adminID(ctx)
	if err != nil {
		return nil, err
	}
	link, err := h.svc.AdminViewURL(ctx, admin, req.EvidenceId.String())
	if err != nil {
		return nil, err
	}
	return adminapi.GetAdminEvidenceViewUrl200JSONResponse{Url: link.URL, ExpiresAt: link.ExpiresAt.UTC().Truncate(time.Second)}, nil
}

// ApproveContribution approves a pending entry.
func (h *ReviewHandlers) ApproveContribution(ctx context.Context, req adminapi.ApproveContributionRequestObject) (adminapi.ApproveContributionResponseObject, error) {
	admin, err := adminID(ctx)
	if err != nil {
		return nil, err
	}
	var fix *Correction
	if req.Body != nil && req.Body.Correction != nil {
		c := req.Body.Correction
		fix = &Correction{Institution: c.Institution, Reference: c.Reference, Reason: c.Reason}
		if c.Amount != nil {
			fix.AmountMinor = &c.Amount.AmountMinor
		}
		if c.ContributionDate != nil {
			fix.Date = &c.ContributionDate.Time
		}
	}
	d, err := h.svc.Approve(ctx, admin, req.ContributionId.String(), fix)
	if err != nil {
		return nil, err
	}
	return adminapi.ApproveContribution200JSONResponse(toDecision(d)), nil
}

// RejectContribution sends a pending entry back with a reason.
func (h *ReviewHandlers) RejectContribution(ctx context.Context, req adminapi.RejectContributionRequestObject) (adminapi.RejectContributionResponseObject, error) {
	admin, err := adminID(ctx)
	if err != nil {
		return nil, err
	}
	d, err := h.svc.Reject(ctx, admin, req.ContributionId.String(), string(req.Body.ReasonCode), deref(req.Body.Note))
	if err != nil {
		return nil, err
	}
	return adminapi.RejectContribution200JSONResponse(toDecision(d)), nil
}

// VoidContribution takes an entry out of every count for good.
func (h *ReviewHandlers) VoidContribution(ctx context.Context, req adminapi.VoidContributionRequestObject) (adminapi.VoidContributionResponseObject, error) {
	admin, err := adminID(ctx)
	if err != nil {
		return nil, err
	}
	d, err := h.svc.Void(ctx, admin, req.ContributionId.String(), string(req.Body.ReasonCode), req.Body.Note)
	if err != nil {
		return nil, err
	}
	return adminapi.VoidContribution200JSONResponse(toDecision(d)), nil
}
