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
			name:    "valid closing tag with space",
			html:    "<html><body></html >",
			wantErr: false,
		},
		{
			name:    "empty string",
			html:    "",
			wantErr: true,
		},
		{
			name:    "missing closing html tag",
			html:    "<html><body>hello</body>",
			wantErr: true,
		},
		{
			name:    "fragment without html tags",
			html:    "<div>hello</div>",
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
