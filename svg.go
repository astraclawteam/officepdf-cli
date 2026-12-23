package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

var svgDimensionPattern = regexp.MustCompile(`(?i)\b(width|height)="([0-9]+(?:\.[0-9]+)?)cm"`)

// svgToPDFCommand is intentionally unaware of DiagramSpec and layout. OfficeCLI
// owns those contracts and emits final SVG; OfficePDF only turns an accepted SVG
// rendering into an inspected PDF, preserving the single diagram authority.
func svgToPDFCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["out"] == "" {
		return errors.New(commandUsage("svg-to-pdf"))
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(input), ".svg") {
		return errors.New("svg-to-pdf input must use the .svg extension")
	}
	target, err := filepath.Abs(opts["out"])
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(target), ".pdf") {
		return errors.New("svg-to-pdf output must use the .pdf extension")
	}
	force := opts["force"] == "true"
	if err := refuseExisting(target, force); err != nil {
		return err
	}
	browser := findBrowser(opts["browser"])
	if browser == "" {
		return errors.New("svg-to-pdf requires Chrome, Chromium or Edge; pass --browser with an executable path")
	}
	width, height, err := renderSVGToPDFFile(input, target, browser, force)
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "svg-to-pdf", "source": input, "output": target, "widthCm": width, "heightCm": height})
	return nil
}

func renderSVGToPDFFile(input, target, browser string, force bool) (float64, float64, error) {
	svg, err := os.ReadFile(input)
	if err != nil {
		return 0, 0, err
	}
	if err := validateStandaloneSVG(svg); err != nil {
		return 0, 0, err
	}
	width, height, err := svgDimensionsCM(string(svg))
	if err != nil {
		return 0, 0, err
	}
	staged, err := os.CreateTemp(filepath.Dir(target), ".officepdf-diagram-*.pdf")
	if err != nil {
		return 0, 0, err
	}
	stagedPath := staged.Name()
	_ = staged.Close()
	defer os.Remove(stagedPath)
	if err := printSVG(browser, svg, width, height, stagedPath); err != nil {
		return 0, 0, err
	}
	data, err := os.ReadFile(stagedPath)
	if err != nil {
		return 0, 0, err
	}
	if len(data) < 1024 || !strings.HasPrefix(string(data[:5]), "%PDF-") {
		return 0, 0, errors.New("browser returned an invalid or empty PDF")
	}
	if err := replaceOutput(stagedPath, target, force); err != nil {
		return 0, 0, err
	}
	return width, height, nil
}

func svgDimensionsCM(svg string) (float64, float64, error) {
	values := map[string]float64{}
	for _, match := range svgDimensionPattern.FindAllStringSubmatch(svg, -1) {
		value, err := strconv.ParseFloat(match[2], 64)
		if err != nil || value <= 0 || value > 200 {
			return 0, 0, errors.New("SVG page dimensions must be finite values between 0 and 200 cm")
		}
		values[strings.ToLower(match[1])] = value
	}
	if values["width"] == 0 || values["height"] == 0 {
		return 0, 0, errors.New("SVG must declare width and height in centimeters")
	}
	return values["width"], values["height"], nil
}

func validateStandaloneSVG(svg []byte) error {
	if len(svg) == 0 || len(svg) > 16*1024*1024 {
		return errors.New("SVG must contain between 1 byte and 16 MiB")
	}
	lower := bytes.ToLower(svg)
	for _, forbidden := range [][]byte{
		[]byte("<script"), []byte("<foreignobject"), []byte("<iframe"), []byte("<image"),
		[]byte("xlink:href"), []byte(" href="), []byte("@import"), []byte("url("),
		[]byte("<!doctype"), []byte("<!entity"),
	} {
		if bytes.Contains(lower, forbidden) {
			return errors.New("SVG contains an executable or external-resource construct")
		}
	}
	return nil
}

func printSVG(browser string, svg []byte, width, height float64, target string) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		_, _ = io.WriteString(w, fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>@page{size:%scm %scm;margin:0}html,body{margin:0;width:%scm;height:%scm;overflow:hidden}body>svg{display:block;width:100%%;height:100%%}</style></head><body>`, floatString(width), floatString(height), floatString(width), floatString(height)))
		_, _ = w.Write(svg)
		_, _ = io.WriteString(w, `</body></html>`)
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	profile, err := os.MkdirTemp("", "officepdf-svg-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)
	var browserOutput bytes.Buffer
	allocatorOptions := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browser), chromedp.UserDataDir(profile), chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck, chromedp.Headless, chromedp.DisableGPU,
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-background-mode", true),
		chromedp.CombinedOutput(&browserOutput),
	)
	allocatorContext, cancelAllocator := chromedp.NewExecAllocator(context.Background(), allocatorOptions...)
	defer cancelAllocator()
	browserContext, cancelBrowser := chromedp.NewContext(allocatorContext)
	defer cancelBrowser()
	deadlineContext, cancelDeadline := context.WithTimeout(browserContext, 30*time.Second)
	defer cancelDeadline()
	var pdf []byte
	err = chromedp.Run(deadlineContext,
		chromedp.Navigate("http://"+listener.Addr().String()+"/"),
		chromedp.WaitReady("svg", chromedp.ByQuery),
		chromedp.ActionFunc(func(ctx context.Context) error {
			var printErr error
			pdf, _, printErr = page.PrintToPDF().WithPrintBackground(true).WithPreferCSSPageSize(true).Do(ctx)
			return printErr
		}),
	)
	if err != nil {
		diagnostic := strings.TrimSpace(browserOutput.String())
		if diagnostic != "" {
			return fmt.Errorf("SVG PDF rendering failed: %w: %s", err, diagnostic)
		}
		return fmt.Errorf("SVG PDF rendering failed: %w", err)
	}
	return os.WriteFile(target, pdf, 0o600)
}

func floatString(value float64) string { return strconv.FormatFloat(value, 'f', 3, 64) }
