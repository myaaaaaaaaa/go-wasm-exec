package main

import (
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

var scriptTagRegex = regexp.MustCompile(`(?s)<script.*?</script.*?>`)

// ValidateHTML checks that html is well-formed XML/XHTML.
func ValidateHTML(html string) error {
	// HTML parses the inside of <script> tags differently than a generic XML parser.
	// We need to strip it out for XML validation.
	strippedHTML := scriptTagRegex.ReplaceAllString(html, "")
	if strings.TrimSpace(strippedHTML) == "" {
		return errors.New("HTML is empty")
	}

	decoder := xml.NewDecoder(strings.NewReader(strippedHTML))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
