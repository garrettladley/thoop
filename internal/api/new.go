package api

import "strings"

// New returns a client for the thoop server at baseURL. Unlike the generated
// constructors it takes no options, so it cannot fail.
func New(baseURL string, doer HttpRequestDoer) *ClientWithResponses {
	return &ClientWithResponses{
		ClientInterface: &Client{
			Server: strings.TrimSuffix(baseURL, "/") + "/",
			Client: doer,
		},
	}
}
