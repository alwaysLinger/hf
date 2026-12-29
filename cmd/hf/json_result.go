package main

import (
	"encoding/json"
	"errors"
	"io"
)

// Only code, message and hint are public. Use fixed, actionable text for
// them. The cause may include compiler output, settings or private URLs.
type commandDiagnostic struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	cause   error
}

func diagnostic(code, message, hint string, cause error) error {
	return &commandDiagnostic{code, message, hint, cause}
}

func (d *commandDiagnostic) Error() string {
	if d.cause != nil {
		return d.cause.Error()
	}
	return d.Message + " " + d.Hint
}

func (d *commandDiagnostic) Unwrap() error { return d.cause }

func writeJSONResult(w io.Writer, command string, data any, err error) error {
	result := struct {
		Command string             `json:"command"`
		OK      bool               `json:"ok"`
		Data    any                `json:"data,omitempty"`
		Error   *commandDiagnostic `json:"error,omitempty"`
	}{Command: command, OK: err == nil}
	if err == nil {
		result.Data = data
	} else if !errors.As(err, &result.Error) {
		result.Error = &commandDiagnostic{Code: "command_failed", Message: "Command failed.",
			Hint: "Check permissions and project files, then retry."}
	}
	if err := json.NewEncoder(w).Encode(result); err != nil {
		return errors.New("cannot write JSON result")
	}
	// main prints returned errors to stderr. Keep that channel safe too.
	if result.Error != nil {
		return errors.New(result.Error.Message + " " + result.Error.Hint)
	}
	return nil
}
