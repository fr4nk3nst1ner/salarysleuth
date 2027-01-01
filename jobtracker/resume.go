package main

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// The scripts that read a resume. They run in the visitor's browser: a resume
// never reaches this server. PDF.js is Mozilla's, unchanged; see README.md.
//
//go:embed resume/*.mjs
var resumeFiles embed.FS

const resumeReaderAddress = "/resume-reader/"

var plainHost = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[0-9]+)?$`)

// The address changes with the scripts, so browsers can keep them.
var resumeReaderVersion = func() string {
	sum := sha256.New()
	for _, name := range []string{"reader.mjs", "skills.mjs", "pdf.min.mjs", "pdf.worker.min.mjs"} {
		data, err := resumeFiles.ReadFile("resume/" + name)
		if err != nil {
			panic(err) // Built in, so only a wrong name can cause this.
		}
		sum.Write(data)
	}
	return fmt.Sprintf("%x", sum.Sum(nil)[:8])
}()

func handleResumeReader(w http.ResponseWriter, r *http.Request) {
	version, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, resumeReaderAddress), "/")
	data, err := resumeFiles.ReadFile("resume/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A worker follows the rules its script comes with. These let it load these
	// scripts and nothing else, so a harmful file can't send anything to others,
	// or ask for this site's other pages. Safari holds the reader itself to
	// worker-src, so that can't be 'none'.
	scripts := "'self'"
	if plainHost.MatchString(r.Host) {
		scripts = r.Host + resumeReaderAddress
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src "+scripts+"; connect-src 'none'; worker-src "+scripts)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if version == resumeReaderVersion {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store") // A page opened before an update.
	}
	writeShared(w, data)
}

// handleResumeLink is /resume, an address people can remember for their resume.
func handleResumeLink(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/#resume", http.StatusFound)
}
