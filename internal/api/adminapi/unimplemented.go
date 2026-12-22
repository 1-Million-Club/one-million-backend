// Hand-written, not generated. Kept in step with StrictServerInterface by
// the compile-time check below: when a spec change adds an operation, this
// file stops compiling until a stub is added.

package adminapi

import (
	"context"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// StrictUnimplemented answers every operation with 501 not_implemented. Real
// handlers embed it and override operations as they're built.
type StrictUnimplemented struct{}

var _ StrictServerInterface = StrictUnimplemented{}

// CreateGoogleSession isn't built yet.
func (StrictUnimplemented) CreateGoogleSession(context.Context, CreateGoogleSessionRequestObject) (CreateGoogleSessionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// SignOut isn't built yet.
func (StrictUnimplemented) SignOut(context.Context, SignOutRequestObject) (SignOutResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ApproveContribution isn't built yet.
func (StrictUnimplemented) ApproveContribution(context.Context, ApproveContributionRequestObject) (ApproveContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// RejectContribution isn't built yet.
func (StrictUnimplemented) RejectContribution(context.Context, RejectContributionRequestObject) (RejectContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// VoidContribution isn't built yet.
func (StrictUnimplemented) VoidContribution(context.Context, VoidContributionRequestObject) (VoidContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetAdminEvidenceViewUrl isn't built yet.
func (StrictUnimplemented) GetAdminEvidenceViewUrl(context.Context, GetAdminEvidenceViewUrlRequestObject) (GetAdminEvidenceViewUrlResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetAdminMe isn't built yet.
func (StrictUnimplemented) GetAdminMe(context.Context, GetAdminMeRequestObject) (GetAdminMeResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ListReviewQueue isn't built yet.
func (StrictUnimplemented) ListReviewQueue(context.Context, ListReviewQueueRequestObject) (ListReviewQueueResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetReviewItem isn't built yet.
func (StrictUnimplemented) GetReviewItem(context.Context, GetReviewItemRequestObject) (GetReviewItemResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}
