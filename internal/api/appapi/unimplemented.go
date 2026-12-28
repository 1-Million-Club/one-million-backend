// Hand-written, not generated. Kept in step with StrictServerInterface by
// the compile-time check below: when a spec change adds an operation, this
// file stops compiling until a stub is added.

package appapi

import (
	"context"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// StrictUnimplemented answers every operation with 501 not_implemented. Real
// handlers embed it and override operations as they're built.
type StrictUnimplemented struct{}

var _ StrictServerInterface = StrictUnimplemented{}

// Logout isn't built yet.
func (StrictUnimplemented) Logout(context.Context, LogoutRequestObject) (LogoutResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// RequestOtp isn't built yet.
func (StrictUnimplemented) RequestOtp(context.Context, RequestOtpRequestObject) (RequestOtpResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// VerifyOtp isn't built yet.
func (StrictUnimplemented) VerifyOtp(context.Context, VerifyOtpRequestObject) (VerifyOtpResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// RefreshTokens isn't built yet.
func (StrictUnimplemented) RefreshTokens(context.Context, RefreshTokensRequestObject) (RefreshTokensResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetClaim isn't built yet.
func (StrictUnimplemented) GetClaim(context.Context, GetClaimRequestObject) (GetClaimResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ConfirmClaim isn't built yet.
func (StrictUnimplemented) ConfirmClaim(context.Context, ConfirmClaimRequestObject) (ConfirmClaimResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// DisputeClaim isn't built yet.
func (StrictUnimplemented) DisputeClaim(context.Context, DisputeClaimRequestObject) (DisputeClaimResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ListContributions isn't built yet.
func (StrictUnimplemented) ListContributions(context.Context, ListContributionsRequestObject) (ListContributionsResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// CreateContribution isn't built yet.
func (StrictUnimplemented) CreateContribution(context.Context, CreateContributionRequestObject) (CreateContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetContribution isn't built yet.
func (StrictUnimplemented) GetContribution(context.Context, GetContributionRequestObject) (GetContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// UpdateContribution isn't built yet.
func (StrictUnimplemented) UpdateContribution(context.Context, UpdateContributionRequestObject) (UpdateContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// AttachEvidence isn't built yet.
func (StrictUnimplemented) AttachEvidence(context.Context, AttachEvidenceRequestObject) (AttachEvidenceResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ResubmitContribution isn't built yet.
func (StrictUnimplemented) ResubmitContribution(context.Context, ResubmitContributionRequestObject) (ResubmitContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// WithdrawContribution isn't built yet.
func (StrictUnimplemented) WithdrawContribution(context.Context, WithdrawContributionRequestObject) (WithdrawContributionResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// CreateUploadUrl isn't built yet.
func (StrictUnimplemented) CreateUploadUrl(context.Context, CreateUploadUrlRequestObject) (CreateUploadUrlResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetEvidenceViewUrl isn't built yet.
func (StrictUnimplemented) GetEvidenceViewUrl(context.Context, GetEvidenceViewUrlRequestObject) (GetEvidenceViewUrlResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ListInstitutions isn't built yet.
func (StrictUnimplemented) ListInstitutions(context.Context, ListInstitutionsRequestObject) (ListInstitutionsResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetLeaderboard isn't built yet.
func (StrictUnimplemented) GetLeaderboard(context.Context, GetLeaderboardRequestObject) (GetLeaderboardResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetMe isn't built yet.
func (StrictUnimplemented) GetMe(context.Context, GetMeRequestObject) (GetMeResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// UpdateMe isn't built yet.
func (StrictUnimplemented) UpdateMe(context.Context, UpdateMeRequestObject) (UpdateMeResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ShuffleAvatar isn't built yet.
func (StrictUnimplemented) ShuffleAvatar(context.Context, ShuffleAvatarRequestObject) (ShuffleAvatarResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetDashboard isn't built yet.
func (StrictUnimplemented) GetDashboard(context.Context, GetDashboardRequestObject) (GetDashboardResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetTarget isn't built yet.
func (StrictUnimplemented) GetTarget(context.Context, GetTargetRequestObject) (GetTargetResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// SetTarget isn't built yet.
func (StrictUnimplemented) SetTarget(context.Context, SetTargetRequestObject) (SetTargetResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// RegisterDevice isn't built yet.
func (StrictUnimplemented) RegisterDevice(context.Context, RegisterDeviceRequestObject) (RegisterDeviceResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetNotificationPreferences isn't built yet.
func (StrictUnimplemented) GetNotificationPreferences(context.Context, GetNotificationPreferencesRequestObject) (GetNotificationPreferencesResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// UpdateNotificationPreferences isn't built yet.
func (StrictUnimplemented) UpdateNotificationPreferences(context.Context, UpdateNotificationPreferencesRequestObject) (UpdateNotificationPreferencesResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ListNotifications isn't built yet.
func (StrictUnimplemented) ListNotifications(context.Context, ListNotificationsRequestObject) (ListNotificationsResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ReadAllNotifications isn't built yet.
func (StrictUnimplemented) ReadAllNotifications(context.Context, ReadAllNotificationsRequestObject) (ReadAllNotificationsResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ReadNotification isn't built yet.
func (StrictUnimplemented) ReadNotification(context.Context, ReadNotificationRequestObject) (ReadNotificationResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// ListLearnItems isn't built yet.
func (StrictUnimplemented) ListLearnItems(context.Context, ListLearnItemsRequestObject) (ListLearnItemsResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}

// GetLearnItem isn't built yet.
func (StrictUnimplemented) GetLearnItem(context.Context, GetLearnItemRequestObject) (GetLearnItemResponseObject, error) {
	return nil, httpx.ErrNotImplemented
}
