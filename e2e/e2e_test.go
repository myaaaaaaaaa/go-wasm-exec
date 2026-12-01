package e2e

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2E(t *testing.T) {
	tmpDir := t.TempDir()
	// Force Windows .exe heresy on all platforms
	execBin := filepath.Join(tmpDir, "go-wasm-exec.exe")

	buildCmd := exec.Command("go", "build", "-o", execBin, "..")
	buildCmd.Stdout = os.Stdout
	buildCmd.Stderr = os.Stderr
	if err := buildCmd.Run(); err != nil {
		t.Fatalf("Failed to build go-wasm-exec: %v", err)
	}

	t.Run("ExitCode", func(t *testing.T) {
		wasmFile := filepath.Join(tmpDir, "main.wasm")
		wasmBuild := exec.Command("go", "build", "-o", wasmFile, "exitcode.go")
		wasmBuild.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		if err := wasmBuild.Run(); err != nil {
			t.Fatalf("Failed to build test wasm: %v", err)
		}

		nativeOut, _ := exec.Command("go", "run", "exitcode.go", "flag1", "flag2", "40", "2").Output()

		testExec := func(t *testing.T, cmd ...string) {
			cmd = append(cmd, wasmFile, "flag1", "flag2", "40", "2")
			runCmd := exec.Command(cmd[0], cmd[1:]...)
			out, err := runCmd.Output()
			if err == nil {
				t.Fatalf("Expected command to fail, but succeeded with output:\n%s", out)
			}

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("Expected *exec.ExitError, got %T: %v", err, err)
			}
			if exitErr.ExitCode() != 42 {
				t.Errorf("Expected exit code 42, got: %d", exitErr.ExitCode())
			}

			if !strings.Contains(string(out), "Hello") {
				t.Errorf("Expected output to contain 'Hello', got:\n%s", out)
			}

			if string(nativeOut) != string(out) {
				t.Errorf("Expected identical output from native and WASM go run, got:\nNative:\n%s\nWASM:\n%s", nativeOut, out)
			}
		}

		t.Run("Deno", func(t *testing.T) { testExec(t, "deno", "run", "-A", "../deno_wasm_exec.js") })
		t.Run("Chromium", func(t *testing.T) { testExec(t, execBin) })
	})

	t.Run("DOM", func(t *testing.T) {
		runCmd := exec.Command("go", "run", "-exec="+execBin, "dom.go")
		runCmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run dom.go with go-wasm-exec: %v\nOutput:\n%s", err, out)
		}

		output := string(out)
		if !strings.Contains(output, "<div>Hello from DOM!</div>") {
			t.Errorf("Expected output to contain '<div>Hello from DOM!</div>', got:\n%s", output)
		}
	})

	t.Run("Screenshot", func(t *testing.T) {
		domWasm := filepath.Join(tmpDir, "dom.wasm")
		wasmBuild := exec.Command("go", "build", "-o", domWasm, "dom.go")
		wasmBuild.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		if err := wasmBuild.Run(); err != nil {
			t.Fatalf("Failed to build dom.wasm: %v", err)
		}

		screenshotPath := filepath.Join(tmpDir, "capture.png")
		runCmd := exec.Command(execBin, "run", "-screenshot", screenshotPath, "-width", "640", "-height", "480", domWasm)
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run screenshot with go-wasm-exec: %v\nOutput:\n%s", err, out)
		}

		if !strings.Contains(string(out), "<div>Hello from DOM!</div>") {
			t.Errorf("Expected output to contain '<div>Hello from DOM!</div>', got:\n%s", out)
		}

		imgBytes, err := os.ReadFile(screenshotPath)
		if err != nil {
			t.Fatalf("Failed to read screenshot %s: %v", screenshotPath, err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(imgBytes))
		if err != nil {
			t.Fatalf("Failed to decode screenshot PNG: %v", err)
		}
		if cfg.Width != 640 || cfg.Height != 480 {
			t.Errorf("Expected screenshot dimensions 640x480, got %dx%d", cfg.Width, cfg.Height)
		}
	})

	t.Run("GoSource", func(t *testing.T) {
		const inlineSrc = `package main; import ("fmt"; "os"); func main() { fmt.Println("inline", os.Args[1:]) }`
		runOut, err := exec.Command(execBin, "run", inlineSrc, "arg1", "arg2").CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run inline Go with go-wasm-exec: %v\nOutput:\n%s", err, runOut)
		}
		if !strings.Contains(string(runOut), "inline [arg1 arg2]") {
			t.Errorf("Expected output to contain 'inline [arg1 arg2]', got:\n%s", runOut)
		}

		bundleOut, err := exec.Command(execBin, "bundle", inlineSrc, "arg1").CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to bundle inline Go with go-wasm-exec: %v\nOutput:\n%s", err, bundleOut)
		}
		if !strings.Contains(string(bundleOut), "<script type=\"module\">") {
			t.Errorf("Expected bundled HTML output, got:\n%s", bundleOut)
		}
	})
}
