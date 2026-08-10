package youtube

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/bagags/music2bb-go/internal/service"
)

func inputError(operation, message string) error {
	return &service.OperationError{Category: service.ErrorInvalidInput, Operation: operation, Platform: service.TargetYouTube, Message: message}
}

func networkError(operation string, err error) error {
	return &service.OperationError{Category: service.ErrorNetwork, Operation: operation, Platform: service.TargetYouTube, Err: err}
}

type apiErrorResponse struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Errors  []struct {
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"errors"`
	} `json:"error"`
}

func decodeAPIError(operation string, response *http.Response) error {
	payload, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	var document apiErrorResponse
	_ = json.Unmarshal(payload, &document)
	reason := ""
	if len(document.Error.Errors) != 0 {
		reason = document.Error.Errors[0].Reason
	}
	message := strings.TrimSpace(document.Error.Message)
	if message == "" {
		message = response.Status
	}
	category := service.ErrorNetwork
	switch reason {
	case "quotaExceeded", "dailyLimitExceeded", "rateLimitExceeded", "userRateLimitExceeded":
		category = service.ErrorQuota
	case "authError", "insufficientPermissions", "youtubeSignupRequired":
		category = service.ErrorAuthentication
	case "playlistNotFound", "videoNotFound", "invalidValue", "invalidResourceType":
		category = service.ErrorInvalidInput
	case "playlistItemsNotAccessible", "playlistContainsMaximumNumberOfVideos", "playlistOperationUnsupported":
		category = service.ErrorWriteFailed
	}
	if response.StatusCode == http.StatusUnauthorized {
		category = service.ErrorAuthentication
	}
	if response.StatusCode == http.StatusTooManyRequests {
		category = service.ErrorQuota
	}
	if reason != "" {
		message = fmt.Sprintf("%s: %s", reason, message)
	}
	return &service.OperationError{Category: category, Operation: operation, Platform: service.TargetYouTube, Message: message}
}
