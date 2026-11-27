package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func getWasmTempDir() string {
	baseDir := os.Getenv("XDG_RUNTIME_DIR")
	if baseDir == "" {
		baseDir = os.TempDir()
	}
	wasmDir := filepath.Join(baseDir, "wasm")
	if err := os.MkdirAll(wasmDir, 0755); err != nil {
		exitf("Error creating wasm temp directory: %v\n", err)
	}
	return wasmDir
}

// exitf prints a formatted string to stderr and exits with status 1.
func exitf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format, args...)
	os.Exit(1)
}

const exitSentinelPrefix = "__GO_WASM_EXIT__:"

//go:embed default.html
var defaultHTMLTemplate string

//go:embed deno_wasm_exec.js
var denoWasmExecJS string

const jsTemplate = `
const outputBuffer = [];
const origLog = console.log;
console.log = (...args) => {
	origLog.apply(console, args);
	outputBuffer.push(args.join(" "));
};

{{.WasmExec}}

const wasmBase64 = "{{.WasmBase64}}";
const bytes = Uint8Array.fromBase64(wasmBase64);

const exitSentinelPrefix = "{{.ExitSentinelPrefix}}";

let exitCode = 0;

const go = new Go();
go.argv = {{.ArgsJSON}};
go.exit = (code) => { exitCode = code };

try {
	const result = await WebAssembly.instantiate(bytes.buffer, go.importObject);
	await go.run(result.instance);
} catch (err) {
	console.error(err);
	exitCode = 1;
}

console.log(exitSentinelPrefix + exitCode);

const pre = document.createElement("pre");
pre.textContent = outputBuffer.join("\n");
document.body.appendChild(pre);

`

// BundleWasmToHTML takes a path to a WASM file and any runtime arguments,
// generating a self-contained HTML string that runs the WASM bundle.
// If an error occurs, it logs to stderr and exits via exitf.
func BundleWasmToHTML(wasmFilePath string, htmlTemplate string, wasmArgs []string) string {
	if err := ValidateHTML(htmlTemplate); err != nil {
		exitf("Error validating HTML template: %v\n", err)
	}

	wasmBytes, err := os.ReadFile(wasmFilePath)
	if err != nil {
		exitf("Error reading %s: %v\n", wasmFilePath, err)
	}

	wasmBase64 := base64.StdEncoding.EncodeToString(wasmBytes)

	// find wasm_exec.js
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		exitf("Error getting GOROOT: %v\n", err)
	}

	gorootDir := string(bytes.TrimSpace(goroot))
	candidates := []string{
		filepath.Join(gorootDir, "lib", "wasm", "wasm_exec.js"),
		filepath.Join(gorootDir, "misc", "wasm", "wasm_exec.js"),
	}

	var wasmExecBytes []byte
	for _, path := range candidates {
		if b, err := os.ReadFile(path); err == nil {
			wasmExecBytes = b
			break
		}
	}
	if wasmExecBytes == nil {
		exitf("Error reading wasm_exec.js\n")
	}

	// We pass ["js", ...] as go_js_wasm_exec traditionally does
	// or ["name", args...]
	fullArgs := append([]string{filepath.Base(wasmFilePath)}, wasmArgs...)
	argsJSON, err := json.Marshal(fullArgs)
	if err != nil {
		exitf("Error marshaling args: %v\n", err)
	}

	t := template.Must(template.New("js").Parse(jsTemplate))
	var buf bytes.Buffer
	err = t.Execute(&buf, map[string]string{
		"WasmExec":           string(wasmExecBytes),
		"WasmBase64":         wasmBase64,
		"ArgsJSON":           string(argsJSON),
		"ExitSentinelPrefix": exitSentinelPrefix,
	})
	if err != nil {
		exitf("Error generating JavaScript: %v\n", err)
	}

	goscriptRegex := regexp.MustCompile(`<goscript.*?>`)
	scriptTag := "<script type=\"module\">" + buf.String() + "</script>"
	html := goscriptRegex.ReplaceAllLiteralString(htmlTemplate, scriptTag)
	if err := ValidateHTML(html); err != nil {
		panic(fmt.Sprintf("BundleWasmToHTML produced invalid HTML: %v", err))
	}
	return html
}

// sendCDP sends a command over WebSocket and blocks until the response with matching id is received.
func sendCDP(ctx context.Context, c *websocket.Conn, id int, method string, params any, result any) error {
	req := map[string]any{
		"id":     id,
		"method": method,
		"params": params,
	}
	if err := wsjson.Write(ctx, c, req); err != nil {
		return err
	}

	for {
		var resp struct {
			ID     int             `json:"id"`
			Error  any             `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := wsjson.Read(ctx, c, &resp); err != nil {
			return err
		}
		if resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return fmt.Errorf("CDP error: %v", resp.Error)
		}

		return json.Unmarshal(resp.Result, result)
	}
}

// RunHTMLInChrome takes a self-contained HTML string, executes it in
// headless Chrome, and pipes the console/websocket output to stdout.
// If an error occurs, it logs to stderr and exits via exitf.
func RunHTMLInChrome(htmlContent string) int {
	wasmTempDir := getWasmTempDir()

	tmpFile, err := os.CreateTemp(wasmTempDir, "htmleval-*.html")
	if err != nil {
		exitf("Error creating temp file: %v\n", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(htmlContent); err != nil {
		exitf("Error writing temp file: %v\n", err)
	}
	tmpFile.Close()

	userDataDir, err := os.MkdirTemp(wasmTempDir, "htmleval-user-data-*")
	if err != nil {
		exitf("Error creating user data dir: %v\n", err)
	}
	defer os.RemoveAll(userDataDir)

	args := []string{
		"--no-first-run",
		"--no-default-browser-check",
		"--headless",
	}

	if os.Getenv("ANTIGRAVITY_AGENT") == "1" {
		fmt.Fprintln(os.Stderr, "Warning: Running Chrome with --no-sandbox")
		args = append(args, "--no-sandbox")
	}

	args = append(args,
		"--disable-background-networking",
		"--enable-features=NetworkService,NetworkServiceInProcess",
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-breakpad",
		"--disable-client-side-phishing-detection",
		"--disable-default-apps",
		"--disable-dev-shm-usage",
		"--disable-extensions",
		"--disable-features=Translate,BlinkGenPropertyTrees",
		"--disable-hang-monitor",
		"--disable-ipc-flooding-protection",
		"--disable-popup-blocking",
		"--disable-prompt-on-repost",
		"--disable-renderer-backgrounding",
		"--disable-sync",
		"--force-color-profile=srgb",
		"--metrics-recording-only",
		"--safebrowsing-disable-auto-update",
		"--enable-automation",
		"--password-store=basic",
		"--use-mock-keychain",
		"--remote-debugging-port=0",
		"--user-data-dir="+userDataDir,
		"about:blank",
	)

	chromeBin := FindChrome()
	if chromeBin == "" {
		exitf("Error: Chrome or Chromium executable not found\n\n%s", ChromeInstallInstructions)
	}

	cmd := exec.Command(chromeBin, args...)
	cmd.Env = append(os.Environ(), "TMPDIR="+wasmTempDir, "TMP="+wasmTempDir, "TEMP="+wasmTempDir)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		exitf("Error piping stderr: %v\n", err)
	}

	if err := cmd.Start(); err != nil {
		exitf("Error starting chrome: %v\n", err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
	}()

	scanner := bufio.NewScanner(stderr)
	var wsURL string
	re := regexp.MustCompile(`ws://[^\s]+`)
	for scanner.Scan() {
		line := scanner.Text()
		if match := re.FindString(line); match != "" {
			wsURL = match
			break
		}
	}
	// Satisfy the linter
	_ = scanner.Err()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second*30)
	defer cancel()

	c, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		exitf("Error dialing browser ws: %v\n", err)
	}
	defer c.Close(websocket.StatusNormalClosure, "")

	var createTarget struct {
		TargetID string `json:"targetId"`
	}
	if err := sendCDP(ctx, c, 1, "Target.createTarget", map[string]any{"url": "about:blank"}, &createTarget); err != nil {
		exitf("Error creating page target: %v\n", err)
	}

	var attachTarget struct {
		SessionID string `json:"sessionId"`
	}
	if err := sendCDP(ctx, c, 2, "Target.attachToTarget", map[string]any{
		"targetId": createTarget.TargetID,
		"flatten":  true,
	}, &attachTarget); err != nil {
		exitf("Error attaching to page target: %v\n", err)
	}

	sessionID := attachTarget.SessionID

	wsjson.Write(ctx, c, map[string]any{
		"id":        3,
		"sessionId": sessionID,
		"method":    "Runtime.enable",
	})
	wsjson.Write(ctx, c, map[string]any{
		"id":        4,
		"sessionId": sessionID,
		"method":    "Page.enable",
	})

	fileURL := "file://" + filepath.ToSlash(tmpFile.Name())
	wsjson.Write(ctx, c, map[string]any{
		"id":        5,
		"sessionId": sessionID,
		"method":    "Page.navigate",
		"params": map[string]any{
			"url": fileURL,
		},
	})

	for {
		var msg struct {
			Method    string `json:"method"`
			SessionID string `json:"sessionId"`
			Params    struct {
				Args []struct {
					Type  string `json:"type"`
					Value any    `json:"value"`
				} `json:"args"`
			} `json:"params"`
		}
		err = wsjson.Read(ctx, c, &msg)
		if err != nil {
			exitf("Error reading from WebSocket: %v\n", err)
		}
		if msg.SessionID != sessionID || msg.Method != "Runtime.consoleAPICalled" {
			continue
		}

		var out []string
		for _, arg := range msg.Params.Args {
			if arg.Value != nil {
				out = append(out, fmt.Sprintf("%v", arg.Value))
			} else if arg.Type == "undefined" {
				out = append(out, "undefined")
			}
		}

		line := strings.Join(out, " ")
		if after, ok := strings.CutPrefix(line, exitSentinelPrefix); ok {
			exitCode, err := strconv.Atoi(strings.TrimSpace(after))
			if err != nil {
				exitf("Error: Could not parse exit code from WASM: %v\n", line)
			}
			return exitCode
		}
		fmt.Println(line)
	}
}

// executeWasm is a helper to combine the bundling and execution phases.
func executeWasm(wasmFile string, args []string) {
	html := BundleWasmToHTML(wasmFile, defaultHTMLTemplate, args)
	code := RunHTMLInChrome(html)
	os.Exit(code)
}

func isWasm(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var buf [4]byte
	if _, err := f.Read(buf[:]); err != nil {
		return false
	}

	return string(buf[:]) == "\x00asm"
}

func parseBundleArgs(bundleArgs []string) (wasmFile, htmlTemplate string, args []string) {
	htmlTemplate = defaultHTMLTemplate

	switch len(bundleArgs) {
	case 0:
		exitf("Usage: %s bundle <binary.wasm> [template.html] [args...]\n", os.Args[0])
	case 1:
		wasmFile = bundleArgs[0]
		if !isWasm(wasmFile) {
			exitf("Error: %s is not a WASM file (missing magic header)\n", wasmFile)
		}
	default:
		arg1 := bundleArgs[0]
		arg2 := bundleArgs[1]

		var htmlFile string
		switch {
		case isWasm(arg1):
			wasmFile = arg1
			htmlFile = arg2
		case isWasm(arg2):
			wasmFile = arg2
			htmlFile = arg1
		default:
			exitf("Error: neither %s nor %s are a WASM file (missing magic header)\n", arg1, arg2)
		}

		b, err := os.ReadFile(htmlFile)
		if err != nil {
			exitf("Error reading HTML template: %v\n", err)
		}
		htmlTemplate = string(b)

		args = bundleArgs[2:]
	}

	return wasmFile, htmlTemplate, args
}

// getGobin returns the GOBIN path, falling back to GOPATH/bin if unset.
func getGobin() (string, error) {
	if gobin := os.Getenv("GOBIN"); gobin != "" {
		return gobin, nil
	}
	out, err := exec.Command("go", "env", "GOBIN").Output()
	if err == nil {
		if gobin := strings.TrimSpace(string(out)); gobin != "" {
			return gobin, nil
		}
	}
	out, err = exec.Command("go", "env", "GOPATH").Output()
	if err == nil {
		if gopath := strings.TrimSpace(string(out)); gopath != "" {
			paths := filepath.SplitList(gopath)
			if len(paths) > 0 && paths[0] != "" {
				return filepath.Join(paths[0], "bin"), nil
			}
		}
	}
	return "", fmt.Errorf("could not determine GOBIN")
}

// installGoJsWasmExec writes deno_wasm_exec.js into GOBIN as go_js_wasm_exec.
func installGoJsWasmExec() (string, error) {
	gobin, err := getGobin()
	if err != nil {
		return "", fmt.Errorf("determining GOBIN: %w", err)
	}
	if err := os.MkdirAll(gobin, 0755); err != nil {
		return "", fmt.Errorf("creating GOBIN directory: %w", err)
	}
	dest := filepath.Join(gobin, "go_js_wasm_exec")
	if err := os.WriteFile(dest, []byte(denoWasmExecJS), 0755); err != nil {
		return "", fmt.Errorf("writing %s: %w", dest, err)
	}
	return dest, nil
}

func help() {
	bin := os.Args[0]
	fmt.Fprintf(os.Stderr, "Usage:\n")
	//fmt.Fprintf(os.Stderr, "  %s install                        - Installs utilities and dependencies\n", bin)
	fmt.Fprintf(os.Stderr, "  %s bundle <binary.wasm> [template.html] [args...] - Prints the bundled HTML to stdout\n", bin)
	fmt.Fprintf(os.Stderr, "  %s run <binary.wasm> [args...]    - Runs the WASM file in headless Chrome\n", bin)
	fmt.Fprintf(os.Stderr, "  %s <binary.wasm> [args...]        - Runs the WASM file (go_js_wasm_exec compatible)\n", bin)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 {
		help()
	}

	command := os.Args[1]

	switch command {
	case "bundle":
		// Subcommand: Print the bundled HTML to stdout instead of running it.
		html := BundleWasmToHTML(parseBundleArgs(os.Args[2:]))

		// Print directly to stdout
		fmt.Println(html)

	case "run":
		// Subcommand: Explicitly run the WASM file in Chrome.
		if len(os.Args) < 3 {
			exitf("Usage: %s run <binary.wasm> [args...]\n", os.Args[0])
		}

		wasmFile := os.Args[2]
		args := os.Args[3:]

		executeWasm(wasmFile, args)

	case "install":
		// Subcommand: Install utilities and dependencies.
		dest, err := installGoJsWasmExec()
		if err != nil {
			exitf("Error installing go_js_wasm_exec: %v\n", err)
		}
		fmt.Printf("Installed go_js_wasm_exec to: %s\n", dest)

		if found, err := exec.LookPath("deno"); err == nil {
			fmt.Println("Deno is installed at:", found)
			fmt.Println("You are good to go!")
		} else {
			fmt.Println("Deno does not appear to be installed. For setup instructions, visit:")
			fmt.Println("https://deno.com/agents.md")
		}

		message := ChromeInstallInstructions
		if chromePath := FindChrome(); chromePath != "" {
			message = "Chromium/Chrome is installed at: " + chromePath + "\nYou are good to go!\n"
		}
		fmt.Print(message)

	default:
		// go_js_wasm_exec compatibility mode.
		// `go run` or `go test` will call this binary directly with the
		// `.wasm` file as the first argument (no subcommand).
		wasmFile := os.Args[1]
		args := os.Args[2:]

		if isWasm(wasmFile) {
			executeWasm(wasmFile, args)
		} else {
			fmt.Fprintln(os.Stderr, wasmFile, "does not appear to be a valid WASM file")
			help()
		}
	}
}
