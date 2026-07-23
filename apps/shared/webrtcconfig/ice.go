package webrtcconfig

import (
	"strings"
	"unicode"

	pion "github.com/pion/webrtc/v4"
)

func ParseURLs(raw string) []string {
	return NormalizeURLs(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}))
}

func NormalizeURLs(urls []string) []string {
	seen := make(map[string]struct{}, len(urls))
	result := make([]string, 0, len(urls))
	for _, raw := range urls {
		url := strings.TrimSpace(raw)
		if url == "" {
			continue
		}
		if _, exists := seen[url]; exists {
			continue
		}
		seen[url] = struct{}{}
		result = append(result, url)
	}
	return result
}

func Configuration(urls []string) pion.Configuration {
	urls = NormalizeURLs(urls)
	if len(urls) == 0 {
		return pion.Configuration{}
	}
	return pion.Configuration{
		ICEServers: []pion.ICEServer{{URLs: urls}},
	}
}
