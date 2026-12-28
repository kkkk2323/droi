package gateway

import "regexp"

// secretParam matches the Pairing Token (token=) and a webhook secret
// (secret=) in a URL's query.
var secretParam = regexp.MustCompile(`(token|secret)=[^&"'\s]+`)

// RedactToken hides the token and webhook secret in a URL inside s, such as
// the dial errors the SDK reports, so an error shown in the window never
// reveals a Pairing Token or a webhook secret.
func RedactToken(s string) string {
	return secretParam.ReplaceAllString(s, "$1=…")
}
