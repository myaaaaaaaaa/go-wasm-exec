package main

import "testing"

func TestValidateHTML(t *testing.T) {
	t.Run("default.html passes", func(t *testing.T) {
		if err := ValidateHTML(defaultHTMLTemplate); err != nil {
			t.Fatalf("ValidateHTML(defaultHTMLTemplate) returned error: %v", err)
		}
	})

	tests := []struct {
		name    string
		html    string
		wantErr bool
	}{
		{
			name:    "valid complete html",
			html:    "<!DOCTYPE html><html><body>hello</body></html>",
			wantErr: false,
		},
		{
			name:    "valid html with non-xml script content",
			html:    "<html><body><script>if (a < b && c > d) {}</script></body></html>",
			wantErr: false,
		},
		{
			name:    "empty string",
			html:    "",
			wantErr: true,
		},
		{
			name:    "only script tag",
			html:    "<script>console.log(1)</script>",
			wantErr: true,
		},
		{
			name:    "missing closing html tag",
			html:    "<html><body>hello</body>",
			wantErr: true,
		},
		{
			name:    "mismatched closing tag",
			html:    "<html><body></div></html>",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateHTML(tc.html)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateHTML(%q) error = %v, wantErr = %v", tc.html, err, tc.wantErr)
			}
		})
	}
}
