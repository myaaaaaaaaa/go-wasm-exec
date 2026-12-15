package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

type exitPanic struct{}

// exitf prints a formatted string to stderr and panics with exitPanic so
// deferred cleanups run before main exits with status 1.
func exitf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format, args...)
	panic(exitPanic{})
}

const exitSentinelPrefix = "__GO_WASM_EXIT__:"

//go:embed default.html
var defaultHTMLTemplate string

//go:embed deno_wasm_exec.js
var denoWasmExecJS string

const DenoInstallInstructions = `
Deno does not appear to be installed. For setup instructions, visit:
https://deno.com/agents.md
`

const jsTemplate = `
const origLog = console.log;

const outputBuffer = [];
console.log = (...args) => {
	origLog.apply(console, args);
	outputBuffer.push(args.join(" "));
};
globalThis.render = async () => {
	if (globalThis.renderConsole) {
		await globalThis.renderConsole(outputBuffer.join("\n"));
	}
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

origLog(exitSentinelPrefix + exitCode);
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

type cdpClient struct {
	ctx       context.Context
	c         *websocket.Conn
	nextID    int
	sessionID string
}

func (cdp *cdpClient) write(method string, params any) (int, error) {
	cdp.nextID++
	id := cdp.nextID

	req := map[string]any{
		"id":     id,
		"method": method,
	}
	if cdp.sessionID != "" {
		req["sessionId"] = cdp.sessionID
	}
	if params != nil {
		req["params"] = params
	}
	return id, wsjson.Write(cdp.ctx, cdp.c, req)
}

// send sends a command over WebSocket and blocks until the response with matching id is received.
func (cdp *cdpClient) send(method string, params any, result any) error {
	id, err := cdp.write(method, params)
	if err != nil {
		return err
	}

	for {
		var resp struct {
			ID     int             `json:"id"`
			Error  any             `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := wsjson.Read(cdp.ctx, cdp.c, &resp); err != nil {
			return err
		}
		if resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return fmt.Errorf("CDP error: %v", resp.Error)
		}
		if result == nil {
			return nil
		}

		return json.Unmarshal(resp.Result, result)
	}
}

func writeTempFile(dir, pattern, content string) string {
	tmpFile, err := os.CreateTemp(dir, pattern)
	if err != nil {
		exitf("Error creating temp file: %v\n", err)
	}
	if _, err := tmpFile.WriteString(content); err != nil {
		tmpFile.Close()
		exitf("Error writing temp file: %v\n", err)
	}
	if err := tmpFile.Close(); err != nil {
		exitf("Error closing temp file: %v\n", err)
	}
	return tmpFile.Name()
}

func mustFindChrome() string {
	chromeBin := FindChrome()
	if chromeBin == "" {
		exitf("Error: Chrome or Chromium executable not found\n\n%s", ChromeInstallInstructions)
	}
	return chromeBin
}

type wasmConfig struct {
	wasmFile string
	args     []string
}

func (w *wasmConfig) parseWasmFlagSet(name string, rawArgs []string, register func(*flag.FlagSet)) error {
	var buf bytes.Buffer
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(&buf)
	fs.Usage = func() {
		fmt.Fprintf(&buf, "Usage: %s %s [flags] <target> [args...]\n", os.Args[0], name)
		fs.PrintDefaults()
	}

	register(fs)
	fs.VisitAll(func(f *flag.Flag) {
		if len(f.Name) < 2 {
			panic(fmt.Sprintf("flag %q is a single-letter shorthand; use descriptive flag names so CLI examples stay readable", f.Name))
		}
	})

	if err := fs.Parse(rawArgs); err != nil {
		return errors.New(strings.TrimSpace(buf.String()))
	}

	posArgs := fs.Args()
	if len(posArgs) < 1 {
		fs.Usage()
		return fmt.Errorf("missing target (WASM binary, Go package, inline Go source, or - for stdin)\n%s", strings.TrimSpace(buf.String()))
	}

	w.wasmFile = posArgs[0]
	w.args = posArgs[1:]
	return nil
}

func isInlineGo(src string) bool {
	var (
		inlinePkgMainRe  = regexp.MustCompile(`\bpackage\s+main\b`)
		inlineFuncMainRe = regexp.MustCompile(`\bfunc\s+main\s*\(`)
	)

	return inlinePkgMainRe.MatchString(src) && inlineFuncMainRe.MatchString(src)
}

// parseGoOverlay splits src into a preamble before the first //go:overlay directive and a map of
// overlay file paths to their contents (empty string for deletions). If src has no directives,
// it returns src with a nil overlays map.
func parseGoOverlay(src string) (preamble string, overlays map[string]string, err error) {
	var (
		curPath  string
		curLines []string
	)

	flush := func() {
		content := strings.Join(curLines, "\n")
		if curPath == "" {
			preamble = content
			return
		}
		if strings.TrimSpace(content) == "" {
			overlays[curPath] = ""
		} else {
			overlays[curPath] = content + "\n"
		}
	}

	scanner := bufio.NewScanner(strings.NewReader(src))
	for lineNum := 1; scanner.Scan(); lineNum++ {
		line := scanner.Text()
		if after, ok := strings.CutPrefix(line, "//go:overlay"); ok && (after == "" || after[0] == ' ' || after[0] == '\t') {
			path := strings.TrimSpace(after)
			if path == "" {
				return "", nil, fmt.Errorf("line %d: //go:overlay directive missing file path", lineNum)
			}
			flush()
			if _, exists := overlays[path]; exists {
				return "", nil, fmt.Errorf("line %d: duplicate //go:overlay for %q", lineNum, path)
			}
			if overlays == nil {
				overlays = make(map[string]string)
			}
			curPath = path
			curLines = nil
			continue
		}
		curLines = append(curLines, line)
	}
	if err := scanner.Err(); err != nil {
		return "", nil, err
	}
	if overlays == nil {
		return src, nil, nil
	}
	flush()
	return preamble, overlays, nil
}

func writeOverlayJSON(tmpDir string, overlays map[string]string) (string, error) {
	replace := make(map[string]string, len(overlays))
	for i, path := range slices.Sorted(maps.Keys(overlays)) {
		key := filepath.FromSlash(path)
		content := overlays[path]
		if content == "" {
			replace[key] = ""
			continue
		}
		backingPath := filepath.Join(tmpDir, fmt.Sprintf("overlay-%d%s", i, filepath.Ext(path)))
		if err := os.WriteFile(backingPath, []byte(content), 0644); err != nil {
			return "", fmt.Errorf("writing overlay file %s: %w", path, err)
		}
		replace[key] = backingPath
	}

	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return "", fmt.Errorf("marshaling overlay JSON: %w", err)
	}

	overlayPath := filepath.Join(tmpDir, "overlay.json")
	if err := os.WriteFile(overlayPath, data, 0644); err != nil {
		return "", fmt.Errorf("writing overlay.json: %w", err)
	}
	return overlayPath, nil
}

func (w *wasmConfig) ensureWasm(stdin io.Reader) error {
	tmpDir, err := os.MkdirTemp(getWasmTempDir(), "wasmbuild-*")
	if err != nil {
		return fmt.Errorf("creating temp build dir: %w", err)
	}
	if absDir, err := filepath.Abs(tmpDir); err == nil {
		tmpDir = absDir
	}

	var overlayPath string
	if w.wasmFile == "-" {
		if stdin == nil {
			panic(`ensureWasm called with target "-" and nil stdin`)
		}
		src, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("reading Go source from stdin: %w", err)
		}
		if len(bytes.TrimSpace(src)) == 0 {
			return errors.New("reading Go source from stdin: input is empty")
		}

		preamble, overlays, err := parseGoOverlay(string(src))
		if err != nil {
			return err
		}
		if len(overlays) > 0 {
			overlayPath, err = writeOverlayJSON(tmpDir, overlays)
			if err != nil {
				return err
			}
			w.wasmFile = "."
		} else {
			w.wasmFile = preamble
		}
	}

	target := w.wasmFile
	var dir string
	if isInlineGo(w.wasmFile) {
		inlineFile := filepath.Join(tmpDir, "main.go")
		if err := os.WriteFile(inlineFile, []byte(w.wasmFile), 0644); err != nil {
			return fmt.Errorf("writing temp main.go: %w", err)
		}
		target = inlineFile
	} else {
		// Not inline Go source; inspect the filesystem for a prebuilt .wasm binary or directory.
		if isWasm(w.wasmFile) {
			return nil
		} else if info, err := os.Stat(w.wasmFile); err == nil && info.IsDir() {
			dir = w.wasmFile
			target = "."
		} else {
			// Remaining targets (.go files or package paths) are resolved by 'go build'.
		}
	}

	tmpMainWasm := filepath.Join(tmpDir, "main.wasm")

	buildArgs := []string{"build"}
	if overlayPath != "" {
		buildArgs = append(buildArgs, "-overlay="+overlayPath)
	}
	buildArgs = append(buildArgs, "-o", tmpMainWasm, target)

	cmd := exec.Command("go", buildArgs...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building WASM from %s: %w", target, err)
	}
	if !isWasm(tmpMainWasm) {
		return fmt.Errorf("%s did not produce a WASM binary (expected a main package)", target)
	}

	w.wasmFile = tmpMainWasm
	return nil
}

// RunConfig holds execution and optional screenshot settings for running WASM in Chrome.
type RunConfig struct {
	wasmConfig
	screenshot string
	width      int
	height     int
}

// RunWASMInChrome bundles cfg.wasmFile into HTML, executes it in headless Chrome,
// pipes console output to stdout, optionally saves a screenshot, and returns the exit code.
// If an error occurs, it logs to stderr and exits via exitf.
func (cfg RunConfig) RunWASMInChrome() int {
	if (cfg.width > 0) != (cfg.height > 0) {
		panic(fmt.Sprintf("RunWASMInChrome called with partial viewport dimensions: %dx%d", cfg.width, cfg.height))
	}
	if cfg.screenshot != "" && (cfg.width <= 0 || cfg.height <= 0) {
		panic(fmt.Sprintf("RunWASMInChrome called with screenshot %q and invalid dimensions %dx%d", cfg.screenshot, cfg.width, cfg.height))
	}

	htmlContent := BundleWasmToHTML(cfg.wasmFile, defaultHTMLTemplate, cfg.args)
	wasmTempDir := getWasmTempDir()

	tmpPath := writeTempFile(wasmTempDir, "htmleval-*.html", htmlContent)
	defer os.Remove(tmpPath)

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

	cmd := exec.Command(mustFindChrome(), args...)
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

	c.SetReadLimit(-1)

	cdp := cdpClient{ctx: ctx, c: c}

	var createTarget struct {
		TargetID string `json:"targetId"`
	}
	if err := cdp.send("Target.createTarget", map[string]any{"url": "about:blank"}, &createTarget); err != nil {
		exitf("Error creating page target: %v\n", err)
	}

	var attachTarget struct {
		SessionID string `json:"sessionId"`
	}
	if err := cdp.send("Target.attachToTarget", map[string]any{
		"targetId": createTarget.TargetID,
		"flatten":  true,
	}, &attachTarget); err != nil {
		exitf("Error attaching to page target: %v\n", err)
	}

	cdp.sessionID = attachTarget.SessionID

	if err := cdp.send("Runtime.enable", nil, nil); err != nil {
		exitf("Error enabling Runtime domain: %v\n", err)
	}
	if err := cdp.send("Page.enable", nil, nil); err != nil {
		exitf("Error enabling Page domain: %v\n", err)
	}

	if cfg.width > 0 && cfg.height > 0 {
		if err := cdp.send("Emulation.setDeviceMetricsOverride", map[string]any{
			"width":             cfg.width,
			"height":            cfg.height,
			"deviceScaleFactor": 1,
			"mobile":            false,
		}, nil); err != nil {
			exitf("Error setting viewport size: %v\n", err)
		}
	}

	fileURL := "file://" + filepath.ToSlash(tmpPath)
	if _, err := cdp.write("Page.navigate", map[string]any{
		"url": fileURL,
	}); err != nil {
		exitf("Error navigating to page: %v\n", err)
	}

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
		err = wsjson.Read(cdp.ctx, cdp.c, &msg)
		if err != nil {
			exitf("Error reading from WebSocket: %v\n", err)
		}
		if msg.SessionID != cdp.sessionID || msg.Method != "Runtime.consoleAPICalled" {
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
			if cfg.screenshot != "" {
				var eval struct {
					ExceptionDetails any `json:"exceptionDetails"`
				}
				if err := cdp.send("Runtime.evaluate", map[string]any{
					"expression":   "render()",
					"awaitPromise": true,
				}, &eval); err != nil {
					exitf("Error calling render(): %v\n", err)
				}
				if eval.ExceptionDetails != nil {
					exitf("Error in render(): %v\n", eval.ExceptionDetails)
				}

				var capture struct {
					Data string `json:"data"`
				}
				if err := cdp.send("Page.captureScreenshot", map[string]any{
					"format":           "png",
					"optimizeForSpeed": true,
				}, &capture); err != nil {
					exitf("Error capturing screenshot: %v\n", err)
				}
				imgBytes, err := base64.StdEncoding.DecodeString(capture.Data)
				if err != nil {
					exitf("Error decoding screenshot: %v\n", err)
				}
				if err := os.WriteFile(cfg.screenshot, imgBytes, 0644); err != nil {
					exitf("Error writing screenshot: %v\n", err)
				}
			}
			return exitCode
		}
		fmt.Println(line)
	}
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

func parseRunArgs(runArgs []string) (RunConfig, error) {
	var cfg RunConfig
	sizeStr := "1280x720"

	if err := cfg.parseWasmFlagSet("run", runArgs, func(fs *flag.FlagSet) {
		fs.StringVar(&cfg.screenshot, "screenshot", cfg.screenshot, "Optional PNG screenshot output path")
		fs.StringVar(&sizeStr, "size", sizeStr, "Viewport dimensions in pixels (WIDTHxHEIGHT)")
	}); err != nil {
		return RunConfig{}, err
	}

	wStr, hStr, ok := strings.Cut(strings.ToLower(sizeStr), "x")
	if !ok {
		return RunConfig{}, fmt.Errorf("invalid -size %q: expected WIDTHxHEIGHT (e.g. 1280x720)", sizeStr)
	}
	w, err := strconv.Atoi(wStr)
	if err != nil {
		return RunConfig{}, fmt.Errorf("invalid -size %q: invalid width %q", sizeStr, wStr)
	}
	h, err := strconv.Atoi(hStr)
	if err != nil {
		return RunConfig{}, fmt.Errorf("invalid -size %q: invalid height %q", sizeStr, hStr)
	}
	if w <= 0 || h <= 0 {
		return RunConfig{}, fmt.Errorf("width and height must be positive, got %dx%d", w, h)
	}

	cfg.width = w
	cfg.height = h
	return cfg, nil
}

// BundleConfig holds settings for bundling a WASM binary into HTML.
type BundleConfig struct {
	wasmConfig
	htmlTemplate string
	open         bool
}

func parseBundleArgs(bundleArgs []string) (BundleConfig, error) {
	cfg := BundleConfig{
		htmlTemplate: defaultHTMLTemplate,
	}
	var templatePath string

	if err := cfg.parseWasmFlagSet("bundle", bundleArgs, func(fs *flag.FlagSet) {
		fs.StringVar(&templatePath, "template", "", "Optional HTML template file path")
		fs.BoolVar(&cfg.open, "open", false, "Write HTML to a temp file, print its file:// URI, and open it in Chrome (--incognito)")
	}); err != nil {
		return BundleConfig{}, err
	}

	if templatePath != "" {
		b, err := os.ReadFile(templatePath)
		if err != nil {
			return BundleConfig{}, fmt.Errorf("reading HTML template: %w", err)
		}
		cfg.htmlTemplate = string(b)
	}

	return cfg, nil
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

// installGoJsWasmExec is a stopgap that copies the current executable into GOBIN as go_js_wasm_exec.
func installGoJsWasmExec() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locating current executable: %w", err)
	}
	gobin, err := getGobin()
	if err != nil {
		return "", fmt.Errorf("determining GOBIN: %w", err)
	}
	if err := os.MkdirAll(gobin, 0755); err != nil {
		return "", fmt.Errorf("creating GOBIN directory: %w", err)
	}
	src, err := os.Open(exe)
	if err != nil {
		return "", fmt.Errorf("opening %s: %w", exe, err)
	}
	defer src.Close()

	dest := filepath.Join(gobin, "go_js_wasm_exec")
	_ = os.Remove(dest)
	dst, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return "", fmt.Errorf("creating %s: %w", dest, err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return "", fmt.Errorf("copying to %s: %w", dest, err)
	}
	if err := dst.Close(); err != nil {
		return "", fmt.Errorf("closing %s: %w", dest, err)
	}
	return dest, nil
}

func help() {
	bin := os.Args[0]
	fmt.Fprintf(os.Stderr, "Usage:\n")
	//fmt.Fprintf(os.Stderr, "  %s install                        - Installs utilities and dependencies\n", bin)
	fmt.Fprintf(os.Stderr, "  %s bundle [flags] <target> [args...] - Bundles a WASM target into HTML\n", bin)
	fmt.Fprintf(os.Stderr, "  %s run [flags] <target> [args...]    - Runs a WASM target in headless Chrome\n", bin)
	fmt.Fprintf(os.Stderr, "  %s <binary.wasm> [args...]           - Runs a compiled WASM binary (go_js_wasm_exec compatible)\n", bin)
	fmt.Fprintf(os.Stderr, "\nTarget can be a .wasm binary, Go file/directory/package, inline Go source (package main + func main), or - for stdin.\n")
	fmt.Fprintf(os.Stderr, "In go_js_wasm_exec compatibility mode, set WASM_RUNTIME=chrome|deno (default: chrome).\n")
	os.Exit(1)
}

func parseWasmRuntime(runtime string) (string, error) {
	switch runtime {
	case "", "chrome":
		return "chrome", nil
	case "deno":
		return "deno", nil
	default:
		return "", fmt.Errorf("invalid WASM_RUNTIME=%q: expected \"chrome\" or \"deno\"", runtime)
	}
}

func runWasmInDeno(wasmFile string, args []string) int {
	tmpJS := writeTempFile(getWasmTempDir(), "deno_wasm_exec-*.js", denoWasmExecJS)
	defer os.Remove(tmpJS)

	denoArgs := append([]string{"run", "-A", tmpJS, wasmFile}, args...)
	cmd := exec.Command("deno", denoArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if code := exitErr.ExitCode(); code >= 0 {
				return code
			}
			return 1
		}
		exitf("Error running deno: %v\n\n%s", err, DenoInstallInstructions)
	}
	return 0
}

func main() {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(exitPanic); ok {
				os.Exit(1)
			}
			panic(r)
		}
	}()

	if len(os.Args) < 2 {
		help()
	}

	command := os.Args[1]

	switch command {
	case "install":
		// Subcommand: Install utilities and dependencies.
		dest, err := installGoJsWasmExec()
		if err != nil {
			exitf("Error installing go_js_wasm_exec: %v\n", err)
		}
		fmt.Printf("Installed go_js_wasm_exec to: %s\n", dest)

		denoMessage := DenoInstallInstructions
		if found, err := exec.LookPath("deno"); err == nil {
			denoMessage = "Deno is installed at: " + found + "\nYou are good to go!\n"
		}
		fmt.Print(denoMessage)

		chromeMessage := ChromeInstallInstructions
		if chromePath := FindChrome(); chromePath != "" {
			chromeMessage = "Chromium/Chrome is installed at: " + chromePath + "\nYou are good to go!\n"
		}
		fmt.Print(chromeMessage)

	case "bundle":
		// Subcommand: Print the bundled HTML to stdout, or write it to a temp file and open it in Chrome.
		cfg, err := parseBundleArgs(os.Args[2:])
		if err != nil {
			exitf("%v\n", err)
		}
		if err := cfg.ensureWasm(os.Stdin); err != nil {
			exitf("%v\n", err)
		}

		html := BundleWasmToHTML(cfg.wasmFile, cfg.htmlTemplate, cfg.args)
		if !cfg.open {
			fmt.Println(html)
			break
		}

		tmpPath := writeTempFile(getWasmTempDir(), "htmleval-*.html", html)
		uri := "file://" + filepath.ToSlash(tmpPath)
		fmt.Println(uri)

		cmd := exec.Command(mustFindChrome(), "--incognito", uri)
		if err := cmd.Start(); err != nil {
			exitf("Error starting chrome: %v\n", err)
		}

	case "run":
		// Subcommand: Run the WASM file in Chrome, optionally saving a screenshot.
		cfg, err := parseRunArgs(os.Args[2:])
		if err != nil {
			exitf("%v\n", err)
		}
		if err := cfg.ensureWasm(os.Stdin); err != nil {
			exitf("%v\n", err)
		}

		os.Exit(cfg.RunWASMInChrome())

	default:
		// go_js_wasm_exec compatibility mode.
		// `go run` or `go test` will call this binary directly with the
		// `.wasm` file as the first argument (no subcommand).
		wasmFile := os.Args[1]
		args := os.Args[2:]

		if !isWasm(wasmFile) {
			fmt.Fprintln(os.Stderr, wasmFile, "does not appear to be a valid WASM file")
			help()
			return
		}

		runtime, err := parseWasmRuntime(os.Getenv("WASM_RUNTIME"))
		if err != nil {
			exitf("Error: %v\n", err)
		}

		switch runtime {
		case "chrome":
			var cfg RunConfig
			cfg.wasmFile = wasmFile
			cfg.args = args
			os.Exit(cfg.RunWASMInChrome())
		case "deno":
			os.Exit(runWasmInDeno(wasmFile, args))
		default:
			panic(fmt.Sprintf("unexpected WASM runtime %q", runtime))
		}
	}
}
