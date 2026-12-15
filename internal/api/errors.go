package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// APIError represents an error returned by the Hitachi NAS REST API.
type APIError struct {
	StatusCode int
	Method     string
	URL        string
	Code       string
	Message    string
	Details    string
	RequestID  string
	RawBody    []byte
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "HNAS API error %d (%s)", e.StatusCode, http.StatusText(e.StatusCode))
	if e.Method != "" && e.URL != "" {
		fmt.Fprintf(&b, " on %s %s", e.Method, e.URL)
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " [%s]", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if e.Details != "" && e.Details != e.Message {
		fmt.Fprintf(&b, " (%s)", e.Details)
	}
	return b.String()
}

// ParseAPIError extracts structured error fields from an HNAS JSON or plain-text error response.
// HNAS REST API v7/v8/v9 error payloads use {"errorMsg": "...", "errorDetail": {"message": "..."}}.
func ParseAPIError(statusCode int, method, reqURL, requestID string, body []byte) *APIError {
	apiErr := &APIError{
		StatusCode: statusCode,
		Method:     method,
		URL:        reqURL,
		RequestID:  requestID,
		RawBody:    body,
	}

	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return apiErr
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err == nil {
		// HNAS REST API error payloads may nest under "error" or use top-level errorMsg/errorDetail.
		if nested, ok := payload["error"].(map[string]any); ok {
			payload = nested
		}
		apiErr.Code = firstString(payload, "errorCode", "code", "id", "status")
		apiErr.Message = firstString(payload, "errorMsg", "message", "errorMessage", "error", "reason", "title")
		if detailObj, ok := payload["errorDetail"].(map[string]any); ok {
			apiErr.Details = firstString(detailObj, "message", "detail", "description", "cause")
		}
		if apiErr.Details == "" {
			apiErr.Details = firstString(payload, "errorDetail", "details", "detail", "description", "cause")
		}
		if apiErr.Message == "" {
			apiErr.Message = truncateString(trimmed, 300)
		}
		return apiErr
	}

	apiErr.Message = truncateString(trimmed, 300)
	return apiErr
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch s := v.(type) {
			case string:
				if strings.TrimSpace(s) != "" {
					return strings.TrimSpace(s)
				}
			case float64:
				return fmt.Sprintf("%.0f", s)
			}
		}
	}
	return ""
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// IsNotFound reports whether err is a 404 Not Found API error.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.StatusCode == http.StatusNotFound
}

// IsUnauthorized reports whether err is a 401 or 403 authentication/authorization error.
func IsUnauthorized(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.StatusCode == http.StatusUnauthorized || ae.StatusCode == http.StatusForbidden)
}

// IsConflict reports whether err is a 409 Conflict API error.
func IsConflict(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.StatusCode == http.StatusConflict
}

// IsRetryableStatus reports whether an HTTP status code is safe to retry.
func IsRetryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}
