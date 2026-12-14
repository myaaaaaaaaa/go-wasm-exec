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

		stdinCmd := exec.Command(execBin, "run", "-", "arg1", "arg2")
		stdinCmd.Stdin = strings.NewReader("package main\nimport (\"fmt\"; \"os\")\nfunc main() {\n\tfmt.Println(\"stdin\", os.Args[1:])\n}\n")
		stdinOut, err := stdinCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Failed to run stdin Go with go-wasm-exec: %v\nOutput:\n%s", err, stdinOut)
		}
		if !strings.Contains(string(stdinOut), "stdin [arg1 arg2]") {
			t.Errorf("Expected output to contain 'stdin [arg1 arg2]', got:\n%s", stdinOut)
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
