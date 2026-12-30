package utils

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DescriptionFolder, when set, is where ReadDetails keeps each description it
// reads, as compressed plain text named by its hash. Set it before a search.
var DescriptionFolder string

var descriptionFailed sync.Once

// DescriptionFile is where the text with this hash is kept.
func DescriptionFile(folder, hash string) string {
	return filepath.Join(folder, hash[:2], hash+".gz")
}

// keepDescription returns the hash, or nothing if the text isn't kept.
func keepDescription(lines []descriptionLine) string {
	if DescriptionFolder == "" || len(lines) == 0 {
		return ""
	}
	var text strings.Builder
	for _, line := range lines {
		if line.bullet {
			text.WriteString("• ")
		}
		text.WriteString(line.text + "\n")
	}
	sum := sha256.Sum256([]byte(text.String()))
	hash := hex.EncodeToString(sum[:12])
	if err := writeDescription(DescriptionFile(DescriptionFolder, hash), text.String()); err != nil {
		descriptionFailed.Do(func() { fmt.Fprintf(os.Stderr, "Descriptions are not kept: %v\n", err) })
		return ""
	}
	return hash
}

func writeDescription(file, text string) error {
	now := time.Now()
	if err := os.Chtimes(file, now, now); err == nil {
		return nil // The name says it is the same text. Its time says it is still in use.
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	var packed bytes.Buffer
	zip := gzip.NewWriter(&packed)
	zip.Write([]byte(text))
	if err := zip.Close(); err != nil {
		return err
	}
	// Several sources can write at once, so a file appears only when complete.
	part, err := os.CreateTemp(filepath.Dir(file), ".part-")
	if err != nil {
		return err
	}
	defer os.Remove(part.Name())
	_, err = part.Write(packed.Bytes())
	if closeErr := part.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(part.Name(), file)
}
