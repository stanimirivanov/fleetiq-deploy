package main

import (
	"strings"
	"testing"
)

func TestRefuseUnreviewedDownload(t *testing.T) {
	for _, url := range []string{"http://github.com/x", "https://github.com.invalid/x", "https://other@github.com/x", "https://github.com:1234/x", "file:///tmp/x", "https://release-assets.githubusercontent.com/x"} {
		if allowed(url, false) {
			t.Errorf("accepted %s", url)
		}
	}
	if !allowed("https://get.helm.sh/tool", false) || !allowed("https://release-assets.githubusercontent.com/a", true) {
		t.Fatal("expected pinned download route")
	}
}
func TestRefuseOversizedOrChangedSource(t *testing.T) {
	for _, s := range []string{"abcd", "bad"} {
		if _, err := verified(strings.NewReader(s), 3, "88d4266fd4e6338d13b845fcf289579d209c897823b9217da3e161936f031589"); err == nil {
			t.Fatal("invalid source admitted")
		}
	}
}
