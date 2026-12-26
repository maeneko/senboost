package contract

import "fmt"

// Code is a stable protocol error code understood by the UI.
type Code string

const (
	CodeBadRequest       Code = "BAD_REQUEST"
	CodeBusy             Code = "BUSY"
	CodeNoService        Code = "NO_SERVICE"
	CodeEngineFailed     Code = "ENGINE_FAILED"
	CodeProtocolMismatch Code = "PROTOCOL_MISMATCH"
	CodeNoAccess         Code = "NO_ACCESS"

	// Updater codes: reported in UpdateState.Code and returned by UpdateService.
	CodeUpdateNetwork     Code = "UPDATE_NETWORK"
	CodeUpdateAPI         Code = "UPDATE_API"
	CodeUpdateDownload    Code = "UPDATE_DOWNLOAD"
	CodeUpdateChecksum    Code = "UPDATE_CHECKSUM"
	CodeUpdateNoAsset     Code = "UPDATE_NO_ASSET"
	CodeUpdateNoChecksum  Code = "UPDATE_NO_CHECKSUM"
	CodeUpdateUnsupported Code = "UPDATE_UNSUPPORTED"
	CodeUpdateBusy        Code = "UPDATE_BUSY"
	CodeUpdateUnavailable Code = "UPDATE_UNAVAILABLE"
	CodeUpdateLaunch      Code = "UPDATE_LAUNCH"
)

// Error is a protocol error carrying a machine-readable code.
type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return string(e.Code) + ": " + e.Message
}

// NewError builds a protocol error.
func NewError(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Response builds an error response for the given request sequence.
func (e *Error) Response(seq int64) Response {
	return Response{Seq: seq, OK: false, Code: e.Code, Message: e.Message}
}

// ErrorCodeOf extracts the protocol code from err, defaulting to
// ENGINE_FAILED for plain Go errors.
func ErrorCodeOf(err error) Code {
	if pe, ok := err.(*Error); ok {
		return pe.Code
	}
	return CodeEngineFailed
}
