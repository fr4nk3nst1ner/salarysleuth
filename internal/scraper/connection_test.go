package scraper

import "testing"

func TestLinkedInOnlySupportedEncoding(t *testing.T) {
	if got := getLinkedInHeaders("").Get("Accept-Encoding"); got != "gzip" {
		t.Fatalf("unsupported encoding: %s", got)
	}
}
