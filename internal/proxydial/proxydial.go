package proxydial

import (
	"context"
	"net/http"
	"net/url"
)

type selectedProxyKey struct{}

type Transport struct {
	*http.Transport
}

func Wrap(transport *http.Transport) *Transport {
	return &Transport{Transport: transport}
}

func (transport *Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	if transport.Proxy != nil {
		if proxyURL, err := transport.Proxy(request); err == nil && proxyURL != nil {
			request = request.WithContext(context.WithValue(request.Context(), selectedProxyKey{}, proxyURL))
		}
	}
	return transport.Transport.RoundTrip(request)
}

func IsProxyDial(ctx context.Context) bool {
	proxyURL, _ := ctx.Value(selectedProxyKey{}).(*url.URL)
	return proxyURL != nil
}
