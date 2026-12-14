package main

import (
	"maps"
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
	t.Chdir(t.TempDir())

	const (
		wasmFile  = "test.wasm"
		dummyWasm = "\x00asm\x01\x00\x00\x00"
	)
	if err := os.WriteFile(wasmFile, []byte(dummyWasm), 0644); err != nil {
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
	t.Chdir(t.TempDir())

	const (
		wasmFile    = "test.wasm"
		dummyWasm   = "\x00asm\x01\x00\x00\x00"
		htmlFile    = "custom.html"
		htmlContent = "<html><body>custom</body></html>"
	)
	if err := os.WriteFile(wasmFile, []byte(dummyWasm), 0644); err != nil {
		t.Fatalf("failed to create dummy wasm file: %v", err)
	}
	if err := os.WriteFile(htmlFile, []byte(htmlContent), 0644); err != nil {
		t.Fatalf("failed to create custom html file: %v", err)
	}

	t.Run("single wasm file", func(t *testing.T) {
		cfg, err := parseBundleArgs([]string{wasmFile})
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.htmlTemplate != defaultHTMLTemplate {
			t.Errorf("got template %q, want default template", cfg.htmlTemplate)
		}
		if cfg.open {
			t.Errorf("got open %v, want false", cfg.open)
		}
		if len(cfg.args) != 0 {
			t.Errorf("got args %v, want empty", cfg.args)
		}
	})

	t.Run("template flag", func(t *testing.T) {
		cfg, err := parseBundleArgs([]string{"-template", htmlFile, wasmFile})
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.htmlTemplate != htmlContent {
			t.Errorf("got template %q, want %q", cfg.htmlTemplate, htmlContent)
		}
		if cfg.open {
			t.Errorf("got open %v, want false", cfg.open)
		}
		if len(cfg.args) != 0 {
			t.Errorf("got args %v, want empty", cfg.args)
		}
	})

	t.Run("long template flag open flag and wasm args", func(t *testing.T) {
		extraArgs := []string{"--foo", "bar"}
		bundleArgs := append([]string{"--template", htmlFile, "-open", wasmFile}, extraArgs...)
		cfg, err := parseBundleArgs(bundleArgs)
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.htmlTemplate != htmlContent {
			t.Errorf("got template %q, want %q", cfg.htmlTemplate, htmlContent)
		}
		if !cfg.open {
			t.Errorf("got open %v, want true", cfg.open)
		}
		if !slices.Equal(cfg.args, extraArgs) {
			t.Errorf("got args %v, want %v", cfg.args, extraArgs)
		}
	})

	t.Run("wasm args without template", func(t *testing.T) {
		extraArgs := []string{"--foo", "bar"}
		cfg, err := parseBundleArgs(append([]string{wasmFile}, extraArgs...))
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.htmlTemplate != defaultHTMLTemplate {
			t.Errorf("got template %q, want default template", cfg.htmlTemplate)
		}
		if !slices.Equal(cfg.args, extraArgs) {
			t.Errorf("got args %v, want %v", cfg.args, extraArgs)
		}
	})

	t.Run("nested into BundleWasmToHTML", func(t *testing.T) {
		cfg, err := parseBundleArgs([]string{wasmFile})
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		html := BundleWasmToHTML(cfg.wasmFile, cfg.htmlTemplate, cfg.args)
		if !strings.Contains(html, "test.wasm") {
			t.Fatalf("expected bundled HTML to contain filename 'test.wasm'")
		}
	})

	t.Run("stdin target", func(t *testing.T) {
		cfg, err := parseRunArgs([]string{"-screenshot", "out.png", "-size", "640x480", "-", "arg1"})
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != "-" {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, "-")
		}
		if !slices.Equal(cfg.args, []string{"arg1"}) {
			t.Errorf("got args %v, want %v", cfg.args, []string{"arg1"})
		}
	})

	t.Run("package target", func(t *testing.T) {
		cfg, err := parseBundleArgs([]string{"./cmd/app", "--flag"})
		if err != nil {
			t.Fatalf("parseBundleArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != "./cmd/app" {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, "./cmd/app")
		}
		if !slices.Equal(cfg.args, []string{"--flag"}) {
			t.Errorf("got args %v, want %v", cfg.args, []string{"--flag"})
		}
	})

	invalidCases := []struct {
		name string
		args []string
	}{
		{name: "missing wasm", args: []string{"-template", htmlFile}},
		{name: "missing template file", args: []string{"-template", "missing.html", wasmFile}},
		{name: "unknown flag", args: []string{"--unknown", wasmFile}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseBundleArgs(tc.args); err == nil {
				t.Fatalf("parseBundleArgs(%v) succeeded, expected error", tc.args)
			}
		})
	}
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

func TestParseRunArgs(t *testing.T) {
	t.Chdir(t.TempDir())

	const (
		wasmFile  = "test.wasm"
		dummyWasm = "\x00asm\x01\x00\x00\x00"
	)
	if err := os.WriteFile(wasmFile, []byte(dummyWasm), 0644); err != nil {
		t.Fatalf("failed to create dummy wasm file: %v", err)
	}

	t.Run("defaults", func(t *testing.T) {
		cfg, err := parseRunArgs([]string{wasmFile})
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
		if cfg.screenshot != "" {
			t.Errorf("got screenshot %q, want empty", cfg.screenshot)
		}
		if cfg.width != 1280 || cfg.height != 720 {
			t.Errorf("got size %dx%d, want 1280x720", cfg.width, cfg.height)
		}
		if len(cfg.args) != 0 {
			t.Errorf("got args %v, want empty", cfg.args)
		}
	})

	t.Run("single-dash flags", func(t *testing.T) {
		const outPath = "out.png"
		cfg, err := parseRunArgs([]string{"-screenshot", outPath, "-size", "800x600", wasmFile})
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.screenshot != outPath || cfg.width != 800 || cfg.height != 600 {
			t.Errorf("got config %+v, want screenshot=%q width=800 height=600", cfg, outPath)
		}
	})

	t.Run("long flags and wasm args", func(t *testing.T) {
		const outPath = "view.png"
		extraArgs := []string{"--app-flag", "val"}
		in := append([]string{"--screenshot", outPath, "--size", "1024x768", wasmFile}, extraArgs...)
		cfg, err := parseRunArgs(in)
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.screenshot != outPath || cfg.width != 1024 || cfg.height != 768 {
			t.Errorf("got config %+v, want screenshot=%q width=1024 height=768", cfg, outPath)
		}
		if !slices.Equal(cfg.args, extraArgs) {
			t.Errorf("got args %v, want %v", cfg.args, extraArgs)
		}
	})

	t.Run("stdin target", func(t *testing.T) {
		cfg, err := parseRunArgs([]string{"-screenshot", "out.png", "-size", "640x480", "-", "arg1"})
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != "-" {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, "-")
		}
		if !slices.Equal(cfg.args, []string{"arg1"}) {
			t.Errorf("got args %v, want %v", cfg.args, []string{"arg1"})
		}
	})

	t.Run("package target", func(t *testing.T) {
		cfg, err := parseRunArgs([]string{"."})
		if err != nil {
			t.Fatalf("parseRunArgs() unexpected error: %v", err)
		}
		if cfg.wasmFile != "." {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, ".")
		}
	})

	invalidCases := []struct {
		name string
		args []string
	}{
		{name: "missing wasm", args: []string{"-screenshot", "out.png"}},
		{name: "missing x separator", args: []string{"-size", "640", wasmFile}},
		{name: "extra dimension", args: []string{"-size", "640x480x10", wasmFile}},
		{name: "non-numeric size", args: []string{"-size", "ax480", wasmFile}},
		{name: "zero width", args: []string{"-size", "0x480", wasmFile}},
		{name: "negative height", args: []string{"-size", "640x-10", wasmFile}},
		{name: "unknown flag", args: []string{"--unknown", wasmFile}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseRunArgs(tc.args); err == nil {
				t.Fatalf("parseRunArgs(%v) succeeded, expected error", tc.args)
			}
		})
	}
}

func TestWasmConfigEnsureWasm(t *testing.T) {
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

	t.Run("wasm binary is no-op", func(t *testing.T) {
		cfg := wasmConfig{wasmFile: wasmFile}
		if err := cfg.ensureWasm(nil); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}
		if cfg.wasmFile != wasmFile {
			t.Errorf("got wasmFile %q, want %q", cfg.wasmFile, wasmFile)
		}
	})

	t.Run("go project directory", func(t *testing.T) {
		if err := os.Mkdir("proj", 0755); err != nil {
			t.Fatalf("failed to create project dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join("proj", "go.mod"), []byte("module example.com/proj\n\ngo 1.24\n"), 0644); err != nil {
			t.Fatalf("failed to write go.mod: %v", err)
		}
		if err := os.WriteFile(filepath.Join("proj", "main.go"), []byte("package main\nfunc main() {}\n"), 0644); err != nil {
			t.Fatalf("failed to write main.go: %v", err)
		}

		cfg := wasmConfig{wasmFile: "proj"}
		if err := cfg.ensureWasm(nil); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}

		if cfg.wasmFile == "proj" || !isWasm(cfg.wasmFile) {
			t.Errorf("expected cfg.wasmFile to be a built WASM binary, got %q", cfg.wasmFile)
		}
	})

	t.Run("go source file", func(t *testing.T) {
		if err := os.WriteFile("hello.go", []byte("package main\nfunc main() {}\n"), 0644); err != nil {
			t.Fatalf("failed to write hello.go: %v", err)
		}

		cfg := wasmConfig{wasmFile: "hello.go"}
		if err := cfg.ensureWasm(nil); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}

		if cfg.wasmFile == "hello.go" || !isWasm(cfg.wasmFile) {
			t.Errorf("expected cfg.wasmFile to be a built WASM binary, got %q", cfg.wasmFile)
		}
	})

	t.Run("inline go program", func(t *testing.T) {
		const inlineSrc = `package main; import "fmt"; func main() { fmt.Println("hi") }`
		cfg := wasmConfig{wasmFile: inlineSrc}
		if err := cfg.ensureWasm(nil); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}

		if cfg.wasmFile == inlineSrc || !isWasm(cfg.wasmFile) {
			t.Errorf("expected cfg.wasmFile to be a built WASM binary, got %q", cfg.wasmFile)
		}
	})

	t.Run("stdin go program", func(t *testing.T) {
		const stdinSrc = "package main\nimport \"fmt\"\nfunc main() {\n\tfmt.Println(\"Hello, WASM!\")\n}\n"
		cfg := wasmConfig{wasmFile: "-"}
		if err := cfg.ensureWasm(strings.NewReader(stdinSrc)); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}

		if cfg.wasmFile == "-" || !isWasm(cfg.wasmFile) {
			t.Errorf("expected cfg.wasmFile to be a built WASM binary, got %q", cfg.wasmFile)
		}
	})

	t.Run("empty stdin fails", func(t *testing.T) {
		cfg := wasmConfig{wasmFile: "-"}
		if err := cfg.ensureWasm(strings.NewReader("   \n\t")); err == nil {
			t.Fatalf("ensureWasm() succeeded on empty stdin, expected error")
		}
	})

	t.Run("invalid stdin go source fails", func(t *testing.T) {
		cfg := wasmConfig{wasmFile: "-"}
		if err := cfg.ensureWasm(strings.NewReader("package lib\n")); err == nil {
			t.Fatalf("ensureWasm() succeeded on non-main stdin source, expected error")
		}
	})

	t.Run("stdin overlay", func(t *testing.T) {
		overlayDir := t.TempDir()
		t.Chdir(overlayDir)
		if err := os.WriteFile("go.mod", []byte("module example.com/overlay\n\ngo 1.24\n"), 0644); err != nil {
			t.Fatalf("failed to write go.mod: %v", err)
		}
		if err := os.WriteFile("delete-me.go", []byte("package main\nSYNTAX ERROR\n"), 0644); err != nil {
			t.Fatalf("failed to write delete-me.go: %v", err)
		}

		const overlaySrc = `
ignored preamble

//go:overlay main.go
package main
func main() { print_hello() }

//go:overlay delete-me.go

//go:overlay print.go
package main
import "fmt"
func print_hello() { fmt.Println("hello") }
`
		cfg := wasmConfig{wasmFile: "-"}
		if err := cfg.ensureWasm(strings.NewReader(overlaySrc)); err != nil {
			t.Fatalf("ensureWasm() unexpected error: %v", err)
		}
		if !isWasm(cfg.wasmFile) {
			t.Errorf("expected cfg.wasmFile to be a built WASM binary, got %q", cfg.wasmFile)
		}
	})

	t.Run("non-go file fails", func(t *testing.T) {
		cfg := wasmConfig{wasmFile: notWasmFile}
		if err := cfg.ensureWasm(nil); err == nil {
			t.Fatalf("ensureWasm() succeeded on non-go file, expected error")
		}
	})

	t.Run("library package fails", func(t *testing.T) {
		if err := os.Mkdir("lib", 0755); err != nil {
			t.Fatalf("failed to create lib dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join("lib", "go.mod"), []byte("module example.com/lib\n\ngo 1.24\n"), 0644); err != nil {
			t.Fatalf("failed to write go.mod: %v", err)
		}
		if err := os.WriteFile(filepath.Join("lib", "lib.go"), []byte("package lib\n"), 0644); err != nil {
			t.Fatalf("failed to write lib.go: %v", err)
		}

		cfg := wasmConfig{wasmFile: "lib"}
		if err := cfg.ensureWasm(nil); err == nil {
			t.Fatalf("ensureWasm() succeeded on non-main package, expected error")
		}
	})
}

func TestExitfUnwindsDefers(t *testing.T) {
	deferRan := false
	defer func() {
		r := recover()
		if _, ok := r.(exitPanic); !ok {
			t.Fatalf("expected exitPanic, got %T (%v)", r, r)
		}
		if !deferRan {
			t.Fatal("expected deferred cleanup to run before recover")
		}
	}()
	defer func() {
		deferRan = true
	}()

	exitf("")
}

func TestParseWasmRuntime(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: "chrome"},
		{in: "chrome", want: "chrome"},
		{in: "deno", want: "deno"},
		{in: "invalid", wantErr: true},
	}

	for _, tc := range tests {
		got, err := parseWasmRuntime(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("parseWasmRuntime(%q) error = %v, wantErr = %v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("parseWasmRuntime(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseGoOverlay(t *testing.T) {
	t.Run("non-overlay", func(t *testing.T) {
		const src = "package main\nfunc main() {}\n"
		preamble, overlays, err := parseGoOverlay(src)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if preamble != src || overlays != nil {
			t.Fatalf("got (%q, %v), want (%q, nil)", preamble, overlays, src)
		}
	})

	t.Run("parses preamble, additions, and deletions", func(t *testing.T) {
		const src = "this text is ignored\n\n//go:overlay main.go\npackage main\nfunc main() {}\n//go:overlay delete-me.go\n\n\n//go:overlay print.go\npackage main\nfunc p() {}\n"
		preamble, overlays, err := parseGoOverlay(src)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if wantPreamble := "this text is ignored\n"; preamble != wantPreamble {
			t.Fatalf("got preamble %q, want %q", preamble, wantPreamble)
		}
		want := map[string]string{
			"main.go":      "package main\nfunc main() {}\n",
			"delete-me.go": "",
			"print.go":     "package main\nfunc p() {}\n",
		}
		if !maps.Equal(overlays, want) {
			t.Fatalf("got overlays %#v, want %#v", overlays, want)
		}
	})

	t.Run("missing path fails", func(t *testing.T) {
		if _, _, err := parseGoOverlay("//go:overlay   \npackage main\n"); err == nil {
			t.Fatal("expected error for missing path")
		}
	})

	t.Run("duplicate path fails", func(t *testing.T) {
		if _, _, err := parseGoOverlay("//go:overlay a.go\npackage main\n//go:overlay a.go\npackage main\n"); err == nil {
			t.Fatal("expected error for duplicate path")
		}
	})
}
