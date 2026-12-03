package connectors

import (
	"net/url"
	"strings"
	"testing"
)

func FuzzHTTPSRequestPath(f *testing.F) {
	for _, value := range []string{
		"/api2/json/version",
		"/api2/json/cluster/resources",
		"/api2/json/nodes",
		"/api/../version",
		"//example.com/api",
		"/api?type=node",
		"/api/%2f",
		"",
	} {
		f.Add(value)
	}

	f.Fuzz(func(t *testing.T, value string) {
		if !validHTTPSRequestPath(value) {
			return
		}

		requestURL := url.URL{
			Scheme: "https",

			Host: "192.168.1.20:8006",

			Path: value,
		}

		parsed, err := url.Parse(
			requestURL.String(),
		)

		if err != nil {
			t.Fatal("accepted path produced invalid URL")
		}

		if parsed.Scheme != "https" ||
			parsed.Host != "192.168.1.20:8006" ||
			parsed.Path != value ||
			parsed.RawQuery != "" ||
			parsed.Fragment != "" ||
			parsed.User != nil {
			t.Fatal("accepted path changed URL structure")
		}

		if len(value) >
			MaxHTTPSRequestPathBytes {
			t.Fatal("oversized path accepted")
		}
	})
}

func FuzzHTTPSAuthorizationValue(f *testing.F) {
	f.Add(testAuthorization)

	f.Add("")

	f.Add("credential\r\nX-Injected: value")

	f.Add("credential\x00")

	f.Fuzz(func(t *testing.T, value string) {
		if !validAuthorizationValue(value) {
			return
		}

		if len(value) == 0 ||
			len(value) > MaxAuthorizationValueBytes ||
			strings.TrimSpace(value) != value {
			t.Fatal("invalid authorization bounds accepted")
		}

		for index := 0; index < len(value); index++ {
			if value[index] < 0x20 ||
				value[index] > 0x7e {
				t.Fatal(
					"invalid authorization character accepted",
				)
			}
		}
	})
}
