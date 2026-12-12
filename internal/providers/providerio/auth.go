package providerio

import (
	"context"
	"net/http"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/trace"
)

type TokenResolver func(ctx context.Context, forceRefresh bool) (header string, value string, ok bool, err error)

func SendWithAuthRetry(
	ctx context.Context,
	client *http.Client,
	method string,
	url string,
	body []byte,
	base AuthHeaders,
	resolver TokenResolver,
	setExtra func(*http.Request),
	maxAttempts int,
) (*http.Response, error) {
	forceRefresh := false
	for authTry := 0; ; authTry++ {
		headers := base
		if resolver != nil {
			queueSpan := trace.FromContext(ctx).Span(trace.SpanProviderQueue)
			header, value, ok, rerr := resolver(ctx, forceRefresh)
			queueSpan.End()
			if rerr != nil {
				return nil, rerr
			}
			if ok {
				headers = withBearer(base, header, value)
			}
		}
		response, err := SendWithRetry(ctx, client, method, url, body, func(request *http.Request) {
			if setExtra != nil {
				setExtra(request)
			}
			ApplyAuthHeaders(request, headers)
		}, maxAttempts)
		if err != nil {
			return response, err
		}
		if resolver != nil && response.StatusCode == http.StatusUnauthorized && authTry == 0 {
			_ = response.Body.Close()
			forceRefresh = true
			continue
		}
		return response, nil
	}
}

const (
	OAuthAuthHint  = "the provider rejected your account login — reconnect it with /connect (or `qg providers connect`), then retry."
	APIKeyAuthHint = "the provider rejected the API key — check or replace it with /connect (or `qg providers connect`), then retry."
)

func ClassifiedErrorWithAuthHint(statusCode int, message string, authHint string, secrets ...string) string {
	authHint = strings.TrimSpace(authHint)
	authFailure := statusCode == http.StatusUnauthorized || (statusCode == http.StatusForbidden && !isModelNotAllowed(message))
	if authHint == "" || !authFailure {
		return ClassifiedError(statusCode, message, secrets...)
	}
	curated := "auth error: " + authHint
	if detail := strings.TrimSpace(Redact(message, secrets...)); detail != "" {
		return curated + " (provider said: " + detail + ")"
	}
	return curated
}

func withBearer(base AuthHeaders, header, value string) AuthHeaders {
	if strings.TrimSpace(header) == "" {
		header = "Authorization"
	}
	base.APIKey = ""
	base.AuthHeader = header
	base.AuthScheme = ""
	base.AuthHeaderValue = value
	return base
}
