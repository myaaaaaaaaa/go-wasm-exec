package e2e

import (
	"bytes"
	"errors"
	"image"
	"image/color"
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
		nativeOut, _ := exec.Command("go", "run", "exitcode.go", "flag1", "flag2", "40", "2").Output()

		runGoWasm := func(wasmRuntime string) *exec.Cmd {
			cmd := exec.Command("go", "run", "-exec="+execBin, "exitcode.go", "flag1", "flag2", "40", "2")
			cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "WASM_RUNTIME="+wasmRuntime)
			return cmd
		}

		testExec := func(t *testing.T, wasmRuntime string) {
			out, err := runGoWasm(wasmRuntime).Output()
			if err == nil {
				t.Fatalf("Expected command to fail, but succeeded with output:\n%s", out)
			}

			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("Expected *exec.ExitError, got %T: %v", err, err)
			}
			if !strings.Contains(string(exitErr.Stderr), "exit status 42") {
				t.Errorf("Expected stderr to contain 'exit status 42', got:\n%s", exitErr.Stderr)
			}

			if !strings.Contains(string(out), "Hello") {
				t.Errorf("Expected output to contain 'Hello', got:\n%s", out)
			}

			if string(nativeOut) != string(out) {
				t.Errorf("Expected identical output from native and WASM go run, got:\nNative:\n%s\nWASM:\n%s", nativeOut, out)
			}
		}

		t.Run("Deno", func(t *testing.T) { testExec(t, "deno") })
		t.Run("Chrome", func(t *testing.T) { testExec(t, "chrome") })
		t.Run("Invalid", func(t *testing.T) {
			out, err := runGoWasm("invalid").CombinedOutput()
			if err == nil {
				t.Fatalf("Expected invalid WASM_RUNTIME to fail, succeeded with:\n%s", out)
			}
			if !strings.Contains(string(out), "invalid WASM_RUNTIME") {
				t.Errorf("Expected error mentioning invalid WASM_RUNTIME, got:\n%s", out)
			}
			if strings.Contains(string(out), "Hello") {
				t.Errorf("Expected exitcode.go not to run with invalid WASM_RUNTIME, got:\n%s", out)
			}
		})
	})

	t.Run("DOM", func(t *testing.T) {
		runCmd := exec.Command("go", "run", "-exec="+execBin, "dom.go")
		runCmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run dom.go with go-wasm-exec: %v\nOutput:\n%s", err, out)
		}
		if !strings.Contains(string(out), "Hello from DOM!") {
			t.Errorf("Expected output to contain 'Hello from DOM!', got:\n%s", out)
		}

		img, shotOut := captureScreenshot(t, execBin, filepath.Join(tmpDir, "dom.png"), "dom.go")
		if shotOut != string(out) {
			t.Errorf("Expected screenshot run output to match non-screenshot output:\nNon-screenshot:\n%s\nScreenshot:\n%s", out, shotOut)
		}

		wantDOM := color.RGBA{0, 128, 255, 255}
		if got := color.RGBAModel.Convert(img.At(320, 120)).(color.RGBA); got != wantDOM {
			t.Errorf("Expected DOM element pixel at (320, 120) to be %v, got %v", wantDOM, got)
		}
		wantBG := color.RGBA{255, 255, 255, 255}
		if got := color.RGBAModel.Convert(img.At(320, 360)).(color.RGBA); got != wantBG {
			t.Errorf("Expected white page background at (320, 360) to be %v (no terminal overlay), got %v", wantBG, got)
		}
	})

	t.Run("Terminal", func(t *testing.T) {
		img, _ := captureScreenshot(t, execBin, filepath.Join(tmpDir, "terminal.png"), "terminal.go")

		var (
			wantRed   = color.RGBA{255, 0, 0, 255}
			wantGreen = color.RGBA{0, 255, 0, 255}
			wantBlack = color.RGBA{0, 0, 0, 255}

			redCount, greenCount, blackCount int
			redYSum, greenYSum               int64
		)
		bounds := img.Bounds()
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				switch color.RGBAModel.Convert(img.At(x, y)).(color.RGBA) {
				case wantRed:
					redCount++
					redYSum += int64(y)
				case wantGreen:
					greenCount++
					greenYSum += int64(y)
				case wantBlack:
					blackCount++
				}
			}
		}

		if redCount < 10000 {
			t.Errorf("Expected substantial red bar in terminal screenshot, got %d pixels", redCount)
		}
		if greenCount < 10000 {
			t.Errorf("Expected substantial green bar in terminal screenshot, got %d pixels", greenCount)
		}
		if blackCount < 50000 {
			t.Errorf("Expected substantial black terminal background, got %d pixels", blackCount)
		}
		if redCount > 0 && greenCount > 0 && redYSum/int64(redCount) >= greenYSum/int64(greenCount) {
			t.Errorf("Expected red bar above green bar (avg y: red=%d, green=%d)", redYSum/int64(redCount), greenYSum/int64(greenCount))
		}
	})

	t.Run("GoSource", func(t *testing.T) {
		const inlineSrc = `package main; import ("fmt"; "os"); func main() { fmt.Println("inline", os.Args[1:]) }`

		runCmd := exec.Command(execBin, "run", "-", "arg1", "arg2")
		runCmd.Stdin = strings.NewReader(inlineSrc)
		runOut, err := runCmd.CombinedOutput()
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

	t.Run("Overlay", func(t *testing.T) {
		overlayDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(overlayDir, "go.mod"), []byte("module example.com/overlay\n\ngo 1.24\n"), 0644); err != nil {
			t.Fatalf("Failed to write go.mod: %v", err)
		}
		if err := os.WriteFile(filepath.Join(overlayDir, "main.go"), []byte("package main\nfunc main() { println(\"old\") }\n"), 0644); err != nil {
			t.Fatalf("Failed to write main.go: %v", err)
		}
		if err := os.WriteFile(filepath.Join(overlayDir, "delete-me.go"), []byte("package main\nSYNTAX ERROR\n"), 0644); err != nil {
			t.Fatalf("Failed to write delete-me.go: %v", err)
		}

		const overlaySrc = `
this text is ignored

//go:overlay main.go
package main
func main() {
	print_hello()
}
//go:overlay delete-me.go
//go:overlay print.go
package main
import "fmt"
func print_hello() {
	fmt.Println("hello")
}
`
		runCmd := exec.Command(execBin, "run", "-")
		runCmd.Dir = overlayDir
		runCmd.Stdin = strings.NewReader(overlaySrc)
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run overlay Go with go-wasm-exec: %v\nOutput:\n%s", err, out)
		}
		if !strings.Contains(string(out), "hello") || strings.Contains(string(out), "old") {
			t.Errorf("Expected output to contain 'hello' and not 'old', got:\n%s", out)
		}
	})
}

// captureScreenshot runs target with -screenshot at 640x480 and returns the decoded PNG and stdout/stderr output.
func captureScreenshot(t *testing.T, execBin, screenshotPath, target string) (image.Image, string) {
	t.Helper()

	runCmd := exec.Command(execBin, "run", "-screenshot", screenshotPath, "-size", "640x480", target)
	out, err := runCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to run screenshot for %s: %v\nOutput:\n%s", target, err, out)
	}

	imgBytes, err := os.ReadFile(screenshotPath)
	if err != nil {
		t.Fatalf("Failed to read screenshot %s: %v", screenshotPath, err)
	}
	img, err := png.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		t.Fatalf("Failed to decode screenshot PNG %s: %v", screenshotPath, err)
	}
	if bounds := img.Bounds(); bounds.Dx() != 640 || bounds.Dy() != 480 {
		t.Fatalf("Expected screenshot dimensions 640x480 for %s, got %dx%d", target, bounds.Dx(), bounds.Dy())
	}
	return img, string(out)
}
