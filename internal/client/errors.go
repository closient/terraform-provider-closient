package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// APIError is every non-2xx response from the Closient API.
//
// It keeps the raw body around deliberately: Django Ninja returns validation
// detail in shapes that vary per endpoint (a `detail` string, a `message`
// string, or a list of per-field errors), and truncating that to a generic
// "request failed" is exactly the kind of signal-silencing the project
// forbids. The provider surfaces Message when it parsed something useful and
// falls back to the raw body when it did not.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Message    string
	Body       string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.StatusCode)
}

// newAPIError builds an APIError, extracting a human-readable message from the
// documented Closient error shapes where one is present.
func newAPIError(method, path string, statusCode int, body []byte) *APIError {
	apiError := &APIError{
		Method:     method,
		Path:       path,
		StatusCode: statusCode,
		Body:       strings.TrimSpace(string(body)),
	}
	apiError.Message = extractMessage(body)
	return apiError
}

// extractMessage pulls the error text out of the response shapes the Closient
// API actually emits:
//
//	{"detail": "..."}                                   — Django Ninja HttpError
//	{"message": "..."}                                  — ErrorOut schema
//	{"detail": [{"loc": [...], "msg": "..."}, ...]}     — Ninja/pydantic 422
//
// Anything else returns "" and the caller falls back to the raw body.
func extractMessage(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ""
	}

	var envelope struct {
		Detail  json.RawMessage `json:"detail"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return ""
	}

	if len(envelope.Detail) > 0 {
		var asString string
		if err := json.Unmarshal(envelope.Detail, &asString); err == nil && asString != "" {
			return asString
		}

		var asValidation []struct {
			Loc []any  `json:"loc"`
			Msg string `json:"msg"`
		}
		if err := json.Unmarshal(envelope.Detail, &asValidation); err == nil && len(asValidation) > 0 {
			parts := make([]string, 0, len(asValidation))
			for _, item := range asValidation {
				field := fieldFromLoc(item.Loc)
				if field == "" {
					parts = append(parts, item.Msg)
					continue
				}
				parts = append(parts, fmt.Sprintf("%s: %s", field, item.Msg))
			}
			return strings.Join(parts, "; ")
		}
	}

	return envelope.Message
}

// fieldFromLoc renders a pydantic `loc` tuple as a dotted field path, dropping
// the leading "body"/"query" segment that adds nothing for a Terraform user.
func fieldFromLoc(loc []any) string {
	parts := make([]string, 0, len(loc))
	for index, segment := range loc {
		text := fmt.Sprintf("%v", segment)
		if index == 0 && (text == "body" || text == "query" || text == "path") {
			continue
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ".")
}

// IsNotFound reports whether err is a 404 from the API.
//
// Terraform resources use this to drop a remote-deleted object from state on
// refresh instead of failing the plan — the one place where "swallow the
// error" is the correct behaviour, because a 404 on Read is not a failure, it
// is the answer.
func IsNotFound(err error) bool {
	return hasStatus(err, http.StatusNotFound)
}

// IsUnauthorized reports whether err is a 401/403, so the provider can tell
// the user their API key is wrong or under-scoped rather than reporting a
// generic failure.
func IsUnauthorized(err error) bool {
	return hasStatus(err, http.StatusUnauthorized) || hasStatus(err, http.StatusForbidden)
}

// IsConflict reports whether err is a 409.
//
// The Products API documents exactly one meaning for it on create: "If the
// GTIN already exists, returns 409 — use POST /products/{gtin}/claim instead."
// closient_product acts on that rather than failing, because a GTIN already
// present in the shared crowd-sourced catalog is the common case, not an
// error.
func IsConflict(err error) bool {
	return hasStatus(err, http.StatusConflict)
}

func hasStatus(err error, status int) bool {
	var apiError *APIError
	if errors.As(err, &apiError) {
		return apiError.StatusCode == status
	}
	return false
}
