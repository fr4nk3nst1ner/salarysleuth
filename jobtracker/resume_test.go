package main

import (
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func TestResumeAddress(t *testing.T) {
	reply := httptest.NewRecorder()
	handleResumeLink(reply, httptest.NewRequest("GET", "/resume", nil))
	if reply.Code != 302 || reply.Header().Get("Location") != "/#resume" {
		t.Error(reply.Code, reply.Header().Get("Location"))
	}
}

func TestResumeReading(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if output, err := exec.Command(node, "testdata/resume-ui.cjs").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

// A resume is read by a script that may load nothing but its own parts.
func TestResumeReaderIsShutIn(t *testing.T) {
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handleResumeReader(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	address := regexp.MustCompile(`new Worker\('([^']+)', options\)`).FindStringSubmatch(indexPageHTML)
	if address == nil {
		t.Fatal("the page doesn't start the reader")
	}
	folder := strings.TrimSuffix(address[1], "reader.mjs")
	for _, name := range []string{"reader.mjs", "skills.mjs", "pdf.min.mjs", "pdf.worker.min.mjs"} {
		w := get(folder + name)
		if w.Code != 200 || w.Body.Len() == 0 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
		if got := w.Header().Get("Content-Security-Policy"); got != "default-src 'none'; script-src example.com/resume-reader/; connect-src 'none'; worker-src example.com/resume-reader/" {
			t.Errorf("%s may do more: %q", name, got)
		}
	}
	odd := httptest.NewRequest("GET", folder+"reader.mjs", nil)
	odd.Host = "x.test *; script-src *"
	w := httptest.NewRecorder()
	if handleResumeReader(w, odd); !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self';") {
		t.Errorf("a strange address changed the rules: %q", w.Header().Get("Content-Security-Policy"))
	}
	if w := get("/resume-reader/older/reader.mjs"); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("a page opened before an update: %d %v", w.Code, w.Header())
	}
	for _, path := range []string{"/resume-reader/", "/resume-reader/x/", "/resume-reader/x/../resume.go", "/resume-reader/x/../../page/index.html", "/resume-reader/x/LICENSE.pdfjs"} {
		if w := get(path); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

// Mozilla's files, exactly as in pdfjs-dist 6.5.438 (legacy/build) on npm.
func TestPDFReaderIsMozillas(t *testing.T) {
	for name, want := range map[string]string{
		"pdf.min.mjs":        "522ad2c83bc8a0010e7f0cc60d0892b77c8d2bf2c9702dc12288311d94270f42",
		"pdf.worker.min.mjs": "b4c8353ded0d88d2e2009574a29eb4e0c3ff7e942ecdf51ef5f71566a9667f31",
	} {
		data, err := resumeFiles.ReadFile("resume/" + name)
		if got := fmt.Sprintf("%x", sha256.Sum256(data)); err != nil || got != want {
			t.Errorf("%s changed: %s %v", name, got, err)
		}
	}
}
