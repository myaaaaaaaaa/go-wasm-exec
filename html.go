package main

import (
	"errors"
	"strings"
)

// ValidateHTML checks that html contains the required closing tag marker.
func ValidateHTML(html string) error {
	if !strings.Contains(html, "</html") {
		return errors.New("invalid HTML: missing </html")
	}
	return nil
}
