package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func checkBundleWasmToHTML(t *testing.T, wasmFilePath string, wasmArgs []string) string {
	t.Helper()
	html := BundleWasmToHTML(wasmFilePath, defaultHTMLTemplate, wasmArgs)
	if html == "" {
		t.Fatal("BundleWasmToHTML() returned empty HTML string")
	}
	if strings.Contains(html, "<goscript") {
		t.Fatalf("expected <goscript /> tag to be replaced in bundled HTML")
	}

	return html
}

func TestBundleWasmToHTML(t *testing.T) {
	dummyContent := []byte("\x00asm\x01\x00\x00\x00")
	wasmFile := filepath.Join(t.TempDir(), "test.wasm")
	if err := os.WriteFile(wasmFile, dummyContent, 0644); err != nil {
		t.Fatalf("failed to create dummy wasm file: %v", err)
	}

	t.Run("without args", func(t *testing.T) {
		html := checkBundleWasmToHTML(t, wasmFile, nil)
		if !strings.Contains(html, "test.wasm") {
			t.Fatalf("expected bundled HTML to contain filename 'test.wasm'")
		}
	})

	t.Run("with args", func(t *testing.T) {
		args := []string{"--test-flag", "value"}
		html := checkBundleWasmToHTML(t, wasmFile, args)
		for _, arg := range args {
			if !strings.Contains(html, arg) {
				t.Fatalf("expected bundled HTML to contain argument %q", arg)
			}
		}
	})
}

func TestParseBundleArgs(t *testing.T) {
	dummyContent := []byte("\x00asm\x01\x00\x00\x00")
	tmpDir := t.TempDir()
	wasmFile := filepath.Join(tmpDir, "test.wasm")
	if err := os.WriteFile(wasmFile, dummyContent, 0644); err != nil {
		t.Fatalf("failed to create dummy wasm file: %v", err)
	}

	htmlContent := "<html><body>custom</body></html>"
	htmlFile := filepath.Join(tmpDir, "custom.html")
	if err := os.WriteFile(htmlFile, []byte(htmlContent), 0644); err != nil {
		t.Fatalf("failed to create custom html file: %v", err)
	}

	t.Run("single wasm file", func(t *testing.T) {
		wasm, tmpl, args := parseBundleArgs([]string{wasmFile})
		if wasm != wasmFile {
			t.Errorf("got wasmFile %q, want %q", wasm, wasmFile)
		}
		if tmpl != defaultHTMLTemplate {
			t.Errorf("got template %q, want default template", tmpl)
		}
		if len(args) != 0 {
			t.Errorf("got args %v, want empty", args)
		}
	})

	t.Run("wasm file and html template", func(t *testing.T) {
		wasm, tmpl, args := parseBundleArgs([]string{wasmFile, htmlFile})
		if wasm != wasmFile {
			t.Errorf("got wasmFile %q, want %q", wasm, wasmFile)
		}
		if tmpl != htmlContent {
			t.Errorf("got template %q, want %q", tmpl, htmlContent)
		}
		if len(args) != 0 {
			t.Errorf("got args %v, want empty", args)
		}
	})

	t.Run("html template and wasm file reversed", func(t *testing.T) {
		wasm, tmpl, args := parseBundleArgs([]string{htmlFile, wasmFile})
		if wasm != wasmFile {
			t.Errorf("got wasmFile %q, want %q", wasm, wasmFile)
		}
		if tmpl != htmlContent {
			t.Errorf("got template %q, want %q", tmpl, htmlContent)
		}
		if len(args) != 0 {
			t.Errorf("got args %v, want empty", args)
		}
	})

	t.Run("with args", func(t *testing.T) {
		extraArgs := []string{"--foo", "bar"}
		bundleArgs := append([]string{wasmFile, htmlFile}, extraArgs...)
		wasm, tmpl, args := parseBundleArgs(bundleArgs)
		if wasm != wasmFile {
			t.Errorf("got wasmFile %q, want %q", wasm, wasmFile)
		}
		if tmpl != htmlContent {
			t.Errorf("got template %q, want %q", tmpl, htmlContent)
		}
		if !slices.Equal(args, extraArgs) {
			t.Errorf("got args %v, want %v", args, extraArgs)
		}
	})

	t.Run("nested into BundleWasmToHTML", func(t *testing.T) {
		html := BundleWasmToHTML(parseBundleArgs([]string{wasmFile}))
		if !strings.Contains(html, "test.wasm") {
			t.Fatalf("expected bundled HTML to contain filename 'test.wasm'")
		}
	})
}

func TestInstallGoJsWasmExec(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("GOBIN", tmpDir)

	dest, err := installGoJsWasmExec()
	if err != nil {
		t.Fatalf("installGoJsWasmExec() failed: %v", err)
	}

	expectedDest := filepath.Join(tmpDir, "go_js_wasm_exec")
	if dest != expectedDest {
		t.Errorf("got %q, want %q", dest, expectedDest)
	}

	content, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("failed to read installed file: %v", err)
	}

	if string(content) != denoWasmExecJS {
		t.Errorf("installed content does not match denoWasmExecJS")
	}

	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("failed to stat installed file: %v", err)
	}

	origPerm := info.Mode().Perm()
	if err := os.Chmod(dest, origPerm|0111); err != nil {
		t.Fatalf("failed to chmod: %v", err)
	}

	info, err = os.Stat(dest)
	if err != nil {
		t.Fatalf("failed to stat again: %v", err)
	}

	newPerm := info.Mode().Perm()
	if origPerm != newPerm {
		t.Errorf("expected %s to be executable, got mode %v", dest, origPerm)
	}
}

func TestParseScreenshotArgs(t *testing.T) {
	t.Chdir(t.TempDir())

	const (
		wasmFile    = "test.wasm"
		notWasmFile = "not.wasm"
		dummyWasm   = "\x00asm\x01\x00\x00\x00"
	)
	if err := os.WriteFile(wasmFile, []byte(dummyWasm), 0644); err != nil {
		t.Fatalf("failed to create dummy wasm file: %v", err)
	}
	if err := os.WriteFile(notWasmFile, []byte("nope"), 0644); err != nil {
		t.Fatalf("failed to create non-wasm file: %v", err)
	}

	t.Run("defaults", func(t *testing.T) {
		cfg, err := parseScreenshotArgs([]string{wasmFile})
		if err != nil {
			t.Fatalf("parseScreenshotArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.output != "screenshot.png" {
			t.Errorf("got output %q, want %q", cfg.output, "screenshot.png")
		}
		if cfg.width != 1280 || cfg.height != 720 {
			t.Errorf("got size %dx%d, want 1280x720", cfg.width, cfg.height)
		}
		if len(cfg.args) != 0 {
			t.Errorf("got args %v, want empty", cfg.args)
		}
	})

	t.Run("short flags", func(t *testing.T) {
		const outPath = "out.png"
		cfg, err := parseScreenshotArgs([]string{"-o", outPath, "-w", "800", "-height", "600", wasmFile})
		if err != nil {
			t.Fatalf("parseScreenshotArgs() unexpected error: %v", err)
		}
		if cfg.output != outPath || cfg.width != 800 || cfg.height != 600 {
			t.Errorf("got config %+v, want output=%q width=800 height=600", cfg, outPath)
		}
	})

	t.Run("long flags and wasm args", func(t *testing.T) {
		const outPath = "view.png"
		extraArgs := []string{"--app-flag", "val"}
		in := append([]string{"--output", outPath, "--width", "1024", "--height", "768", wasmFile}, extraArgs...)
		cfg, err := parseScreenshotArgs(in)
		if err != nil {
			t.Fatalf("parseScreenshotArgs() unexpected error: %v", err)
		}
		if cfg.output != outPath || cfg.width != 1024 || cfg.height != 768 {
			t.Errorf("got config %+v, want output=%q width=1024 height=768", cfg, outPath)
		}
		if !slices.Equal(cfg.args, extraArgs) {
			t.Errorf("got args %v, want %v", cfg.args, extraArgs)
		}
	})

	invalidCases := []struct {
		name string
		args []string
	}{
		{name: "missing wasm", args: []string{"-o", "out.png"}},
		{name: "non-wasm file", args: []string{notWasmFile}},
		{name: "empty output", args: []string{"-o", "", wasmFile}},
		{name: "zero width", args: []string{"-width", "0", wasmFile}},
		{name: "negative height", args: []string{"-height", "-10", wasmFile}},
		{name: "unknown flag", args: []string{"--unknown", wasmFile}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseScreenshotArgs(tc.args); err == nil {
				t.Fatalf("parseScreenshotArgs(%v) succeeded, expected error", tc.args)
			}
		})
	}
}
