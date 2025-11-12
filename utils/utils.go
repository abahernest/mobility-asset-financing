package utils

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

// ErrorResponse represents an error response
type ErrorResponse struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
	Err     error  // Custom field: underlying error
}

// Implement the Error() method to satisfy the error interface
func (e *ErrorResponse) Error() string {
	return fmt.Sprintf("Code %d: %s", e.Status, e.Message)
}

// Optionally, implement the Unwrap method for error chaining
func (e *ErrorResponse) Unwrap() error {
	return e.Err
}

// RespondWithError sends an error response
func RespondWithError(w http.ResponseWriter, err error) {
	var customErr *ErrorResponse
	if errors.As(err, &customErr) {
		RespondWithJSON(w, customErr.Status, customErr.Message)
		return
	}

	RespondWithJSON(w, 500, err.Error())
}

// RespondWithJSON sends a JSON response
func RespondWithJSON(w http.ResponseWriter, code int, payload interface{}) {
	response, err := json.Marshal(payload)
	if err != nil {
		slog.Error("Failed to marshal JSON response", "error", err)
		w.WriteHeader(http.StatusInternalServerError)
		if _, err := w.Write([]byte(`{"status":500,"message":"Internal server error"}`)); err != nil {
			slog.Error("Failed to write error response", "error", err)
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if _, err := w.Write(response); err != nil {
		slog.Error("Failed to write JSON response", "error", err)
	}
}

func RetryOperation(attempts int, sleepMillis int, operation func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		err = operation()
		if err == nil {
			return nil
		}
		slog.Warn("Operation failed, retrying...", "attempt", i+1, "error", err)
		time.Sleep(time.Duration(sleepMillis) * time.Millisecond)
	}
	return fmt.Errorf("operation failed after %d attempts: %w", attempts, err)
}
