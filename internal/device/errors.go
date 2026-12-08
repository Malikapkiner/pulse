package device

import "pulse/internal/apperr"

var (
	ErrOrgNotFound        = apperr.NotFound("org_not_found", "org not found")
	ErrNameTaken          = apperr.Conflict("name_taken", "device name already exists in this org")
	ErrDeviceLimitReached = apperr.Conflict("device_limit_reached", "org has reached its device limit")
)

func invalidInput(message string) error {
	return apperr.Invalid("invalid_input", message)
}
