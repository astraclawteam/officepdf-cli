package main

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

const version = "1.2.20"

const rootUsage = "usage: officepdf <doctor|export|batch-export|svg-to-pdf|render|check|semantic-extract|visual-extract|visual-asset-process|visual-library-promote|visual-library-list|visual-library-attach|project-validate|project-plan|project-execute|project-check|project-impact|project-rollback|enterprise-memory-validate|project-import-markitdown|theme-apply|form-list|form-export|form-fill|form-multifill|merge|split|extract|delete-pages|rotate|reorder|watermark|page-numbers|header-footer|images-to-pdf|validate|info>"

// officeCLIPluginInfo is the public executable-plugin contract consumed by
// OfficeCLI. The same officepdf binary is also the standalone cross-platform
// CLI; desktop products may package this exact artifact without a private
// adapter executable.
const officeCLIPluginInfo = `{"name":"officepdf","version":"1.2.20","protocol":1,"kinds":["exporter"],"extensions":[".pdf"],"supports":["from:docx","from:xlsx","from:pptx"],"idle_timeout_seconds":{"default":120,"verbs":{"export":120}},"runtime":"go"}`

// Populated by scripts/build-runtime.mjs before each target build.
//
//go:embed embed/*
var embeddedFiles embed.FS

const pdfTextFont = "NotoSansSC-Thin"

type result map[string]any

type pdfInfoEnvelope struct {
	Infos []pdfInfo `json:"infos"`
}

type pdfInfo struct {
	Source    string     `json:"source"`
	PageCount int        `json:"pageCount"`
	PageSizes []pageSize `json:"pageSizes"`
	Fonts     []fontInfo `json:"fonts"`
}

type pageSize struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type fontInfo struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Embedded bool   `json:"embedded"`
}

type pageInspection struct {
	Page                  int     `json:"page"`
	WidthPixels           int     `json:"widthPixels"`
	HeightPixels          int     `json:"heightPixels"`
	NonWhiteRatio         float64 `json:"nonWhiteRatio"`
	EdgeContentRatio      float64 `json:"edgeContentRatio"`
	Blank                 bool    `json:"blank"`
	SparseEdgeFragment    bool    `json:"sparseEdgeFragment"`
	ContentTouchesEdge    bool    `json:"contentTouchesEdge"`
	ContentWidthRatio     float64 `json:"contentWidthRatio"`
	ContentHeightRatio    float64 `json:"contentHeightRatio"`
	LowerHalfInkShare     float64 `json:"lowerHalfInkShare"`
	BottomQuarterInkShare float64 `json:"bottomQuarterInkShare"`
	UnderusedLowerPage    bool    `json:"underusedLowerPage"`
	SparseLayout          bool    `json:"sparseLayout"`
}

var (
	xlsxTableCellPattern = regexp.MustCompile(`(?is)<td\b[^>]*>(.*?)</td>`)
	htmlElementPattern   = regexp.MustCompile(`(?is)<[^>]+>`)
	percentagePattern    = regexp.MustCompile(`[+-]?(?:[0-9]{1,3}(?:,[0-9]{3})*|[0-9]+)(?:\.[0-9]+)?[\t \x{00a0}]*%`)
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		if review, ok := err.(*officeProjectReviewRequiredError); ok {
			writeJSON(os.Stderr, result{
				"ok": false, "code": "officeproject.review_required", "message": review.Error(),
				"operation": "project-execute", "projectId": review.ProjectID,
				"reviewMode": review.ReviewMode, "stageId": review.StageID, "stageName": review.StageName,
				"checkpointId": review.CheckpointID, "summary": review.Summary,
				"riskCodes": review.RiskCodes, "committed": false, "paused": true,
			})
			os.Exit(3)
		}
		if acceptance, ok := err.(*officeProjectAcceptanceError); ok {
			writeJSON(os.Stderr, result{
				"ok": false, "code": "officeproject.acceptance_failed", "message": acceptance.Error(),
				"operation": acceptance.Operation, "projectId": acceptance.ProjectID, "committed": false,
				"passed": false, "inspection": acceptance.Inspection,
			})
			os.Exit(1)
		}
		writeJSON(os.Stderr, result{
			"ok": false, "code": "officepdf.failed", "message": err.Error(),
		})
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(rootUsage)
	}
	if len(args) == 1 && args[0] == "--info" {
		fmt.Println(officeCLIPluginInfo)
		return nil
	}
	if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		command := ""
		if len(args) > 1 {
			command = args[1]
		}
		fmt.Println(commandUsage(command))
		return nil
	}
	if len(args) > 1 && (args[1] == "--help" || args[1] == "-h") {
		fmt.Println(commandUsage(args[0]))
		return nil
	}
	switch args[0] {
	case "--version", "version":
		fmt.Println(version)
		return nil
	case "notices":
		data, err := embeddedFiles.ReadFile("embed/THIRD_PARTY_NOTICES.txt")
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(data)
		return err
	case "doctor":
		return doctor(args[1:])
	case "export":
		return exportOffice(args[1:])
	case "batch-export":
		return batchExportOffice(args[1:])
	case "svg-to-pdf":
		return svgToPDFCommand(args[1:])
	case "render":
		return renderPDFCommand(args[1:])
	case "check":
		return checkPDF(args[1:])
	case "semantic-extract":
		return semanticExtractCommand(args[1:])
	case "visual-extract":
		return visualExtractCommand(args[1:])
	case "visual-asset-process":
		return visualAssetProcessCommand(args[1:])
	case "visual-library-promote":
		return visualLibraryPromoteCommand(args[1:])
	case "visual-library-list":
		return visualLibraryListCommand(args[1:])
	case "visual-library-attach":
		return visualLibraryAttachCommand(args[1:])
	case "project-validate":
		return projectValidateCommand(args[1:])
	case "project-plan":
		return projectPlanCommand(args[1:])
	case "project-execute":
		return projectExecuteCommand(args[1:])
	case "project-check":
		return projectCheckCommand(args[1:])
	case "project-impact":
		return projectImpactCommand(args[1:])
	case "project-rollback":
		return projectRollbackCommand(args[1:])
	case "enterprise-memory-validate":
		return enterpriseMemoryValidateCommand(args[1:])
	case "project-import-markitdown":
		return projectImportMarkItDownCommand(args[1:])
	case "theme-apply":
		return themeApplyCommand(args[1:])
	case "form-list", "form-export", "form-fill", "form-multifill":
		return runFormOperation(args[0], args[1:])
	case "merge", "split", "extract", "delete-pages", "rotate", "reorder", "watermark", "page-numbers", "header-footer", "images-to-pdf", "validate", "info":
		return runPDFOperation(args[0], args[1:])
	default:
		return fmt.Errorf("unsupported command: %s", args[0])
	}
}

func commandUsage(command string) string {
	switch command {
	case "doctor":
		return "usage: officepdf doctor [--officecli path] [--browser path]"
	case "export":
		return "usage: officepdf export <source.docx|source.xlsx|source.pptx> --out <output.pdf> [--officecli path] [--browser path] [--force]"
	case "batch-export":
		return "usage: officepdf batch-export <source1> <source2>... --out-dir <directory> [--officecli path] [--browser path] [--force]"
	case "svg-to-pdf":
		return "usage: officepdf svg-to-pdf <diagram.svg> --out <output.pdf> [--browser path] [--force]"
	case "render":
		return "usage: officepdf render <input.pdf> --out-dir <directory> [--pages selection] [--scale number] [--browser path]"
	case "check":
		return "usage: officepdf check <input.pdf> --out-dir <directory> [--source source.xlsx|source.pptx] [--officecli path] [--browser path] [--allow-mixed-page-sizes]"
	case "semantic-extract":
		return "usage: officepdf semantic-extract <input.docx|xlsx|pptx|pdf> [--officecli path] [--browser path]"
	case "visual-extract":
		return "usage: officepdf visual-extract <input.pdf> --out-dir <directory> [--browser path] [--max-images 256] [--max-total-bytes 67108864]"
	case "visual-asset-process":
		return "usage: officepdf visual-asset-process <input-image> [--out normalized.png] [--variants-dir directory] [--role logo|product|team|screenshot|case_photo|icon|evidence|decorative|unknown] [--background auto|transparent|light|dark|both] [--color-temperature neutral|warm|cool --confirmed-by-user] [--force]"
	case "visual-library-promote":
		return "usage: officepdf visual-library-promote <office-project.json> --asset <asset-id[,asset-id...]> --scope <scope> --confirmed-by-user [--authority text] [--library-dir directory]"
	case "visual-library-list":
		return "usage: officepdf visual-library-list [--library-dir directory] [--role logo|product|team|screenshot|case_photo|icon|evidence|decorative]"
	case "visual-library-attach":
		return "usage: officepdf visual-library-attach <office-project.json> --asset <asset-id[,asset-id...]> --out <office-project-with-assets.json> [--library-dir directory] [--force]"
	case "project-validate":
		return "usage: officepdf project-validate <office-project.json>"
	case "project-plan":
		return "usage: officepdf project-plan <office-project.json> [--previous-project previous.json] [--out-dir directory]"
	case "project-execute":
		return "usage: officepdf project-execute <office-project.json> --out-dir <directory> [--officecli path] [--browser path] [--previous-project previous.json --existing-dir previous-output] [--review-mode auto|review|high-risk-review] [--approve-checkpoint id[,id...]] [--events-jsonl] [--task-id id] [--restart=true] [--force]"
	case "project-check":
		return "usage: officepdf project-check <office-project.json> [--out-dir directory] [--officecli path] [--browser path] [--render-dir directory] [--events-jsonl] [--task-id id]"
	case "project-impact":
		return "usage: officepdf project-impact <previous-office-project.json> <current-office-project.json>"
	case "project-rollback":
		return "usage: officepdf project-rollback --out-dir <directory>"
	case "enterprise-memory-validate":
		return "usage: officepdf enterprise-memory-validate <enterprise-memory.json>"
	case "project-import-markitdown":
		return "usage: officepdf project-import-markitdown <markitdown-batch-receipt.json> --out <office-project.json> [--force]"
	case "theme-apply":
		return "usage: officepdf theme-apply <document.docx|xlsx|pptx> --theme <theme.json> --officecli <path>"
	case "form-list":
		return "usage: officepdf form-list <input.pdf>"
	case "form-export":
		return "usage: officepdf form-export <input.pdf> --out <fields.json> [--force]"
	case "form-fill":
		return "usage: officepdf form-fill <input.pdf> --data <fields.json> --out <output.pdf> [--force]"
	case "form-multifill":
		return "usage: officepdf form-multifill <input.pdf> --data <records.json|records.csv> --out-dir <directory> [--mode single|merge] [--out output.pdf] [--force]"
	case "merge":
		return "usage: officepdf merge <input1.pdf> <input2.pdf>... --out <output.pdf> [--force]"
	case "split":
		return "usage: officepdf split <input.pdf> --out-dir <directory> [--span pages] [--force]"
	case "extract":
		return "usage: officepdf extract <input.pdf> --pages <selection> --out <output.pdf> [--force]"
	case "delete-pages":
		return "usage: officepdf delete-pages <input.pdf> --pages <selection> --out <output.pdf> [--force]"
	case "rotate":
		return "usage: officepdf rotate <input.pdf> --degrees <90|180|270> --out <output.pdf> [--pages selection] [--force]"
	case "reorder":
		return "usage: officepdf reorder <input.pdf> --pages <ordered-selection> --out <output.pdf> [--force]"
	case "watermark":
		return "usage: officepdf watermark <input.pdf> --text <text> --out <output.pdf> [--position code] [--font-size points] [--opacity number] [--pages selection] [--force]"
	case "page-numbers":
		return "usage: officepdf page-numbers <input.pdf> --out <output.pdf> [--position code] [--font-size points] [--pages selection] [--force]"
	case "header-footer":
		return "usage: officepdf header-footer <input.pdf> --out <output.pdf> [--header text] [--footer text] [--force]"
	case "images-to-pdf":
		return "usage: officepdf images-to-pdf <image1> <image2>... --out <output.pdf> [--layout description] [--force]"
	case "validate", "info":
		return fmt.Sprintf("usage: officepdf %s <input.pdf>", command)
	default:
		return rootUsage + "\nRun officepdf <command> --help for command details."
	}
}

func batchExportOffice(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) == 0 || opts["out-dir"] == "" {
		return errors.New("usage: officepdf batch-export <source1> <source2>... --out-dir <directory> [--officecli path] [--browser path] [--force]")
	}
	outDir, err := filepath.Abs(opts["out-dir"])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	targets := map[string]string{}
	for _, source := range positional {
		extension := strings.ToLower(filepath.Ext(source))
		if extension != ".docx" && extension != ".xlsx" && extension != ".pptx" {
			return fmt.Errorf("unsupported Office source extension in batch: %s", source)
		}
		target := filepath.Join(outDir, strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))+".pdf")
		key := strings.ToLower(target)
		if existing, found := targets[key]; found {
			return fmt.Errorf("batch output collision between %s and %s", existing, source)
		}
		targets[key] = source
	}
	outputs := []string{}
	for _, source := range positional {
		target := filepath.Join(outDir, strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))+".pdf")
		callArgs := []string{source, "--out", target}
		for _, name := range []string{"officecli", "browser"} {
			if opts[name] != "" {
				callArgs = append(callArgs, "--"+name, opts[name])
			}
		}
		if opts["force"] == "true" {
			callArgs = append(callArgs, "--force")
		}
		if err := exportOffice(callArgs); err != nil {
			return fmt.Errorf("batch export failed for %s: %w", source, err)
		}
		outputs = append(outputs, target)
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "batch-export", "count": len(outputs), "outputs": outputs})
	return nil
}

func doctor(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 0 {
		return errors.New("doctor accepts options only")
	}
	officecli := findOfficeCLI(opts["officecli"])
	browser := findBrowser(opts["browser"])
	engine, pdfcpuErr := materializePDFEngine()
	writeJSON(os.Stdout, result{
		"ok":                        pdfcpuErr == nil,
		"operation":                 "doctor",
		"version":                   version,
		"officecli":                 availability(officecli),
		"browser":                   availability(browser),
		"pdfEngine":                 result{"available": pdfcpuErr == nil, "path": engine.Path, "unicodeTextAvailable": pdfcpuErr == nil, "error": errorString(pdfcpuErr)},
		"officeExportAvailable":     officecli != "" && browser != "" && pdfcpuErr == nil,
		"pageOperationsAvailable":   pdfcpuErr == nil,
		"renderInspectionAvailable": browser != "" && pdfcpuErr == nil,
	})
	return pdfcpuErr
}

func exportOffice(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New("usage: officepdf export <source.docx|xlsx|pptx> --out <target.pdf> [--officecli path] [--browser path] [--force]")
	}
	out := opts["out"]
	if out == "" {
		return errors.New("--out is required")
	}
	source, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	target, err := absoluteOutputFile(out, ".pdf")
	if err != nil {
		return err
	}
	if samePath(source, target) {
		return errors.New("source and target must be different files")
	}
	force := opts["force"] == "true"
	if err := refuseExisting(target, force); err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(source))
	if ext != ".docx" && ext != ".xlsx" && ext != ".pptx" {
		return fmt.Errorf("unsupported Office source extension: %s", ext)
	}
	officecli := findOfficeCLI(opts["officecli"])
	if officecli == "" {
		return errors.New("Office document runtime was not found; install or pass --officecli")
	}
	browser := findBrowser(opts["browser"])
	if browser == "" {
		return errors.New("a supported Chromium browser was not found; install Edge, Chrome, or Chromium, or pass --browser")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp("", "officepdf-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	htmlPath := filepath.Join(temporary, "preview.html")
	previewArgs := []string{"view", source, "html", "-o", htmlPath}
	if ext == ".xlsx" {
		previewArgs = append(previewArgs, "--range", "print-area")
	}
	if err := commandSuccess(officecli, previewArgs...); err != nil {
		return fmt.Errorf("Office preview generation failed: %w", err)
	}
	if err := preparePrintHTML(htmlPath, ext); err != nil {
		return err
	}
	percentageTokens, err := xlsxPercentageTokensFromHTML(htmlPath, ext)
	if err != nil {
		return err
	}
	staged := filepath.Join(filepath.Dir(target), fmt.Sprintf(".%s.%d.staged.pdf", filepath.Base(target), time.Now().UnixNano()))
	defer os.Remove(staged)
	profile := filepath.Join(temporary, "browser-profile")
	url := fileURL(htmlPath)
	browserArgs := []string{
		"--headless=new", "--disable-gpu", "--disable-dev-shm-usage", "--disable-extensions",
		"--js-flags=--max-old-space-size=512", "--no-pdf-header-footer", "--allow-file-access-from-files",
		"--run-all-compositor-stages-before-draw", "--virtual-time-budget=20000", "--no-first-run",
		"--no-default-browser-check", "--hide-scrollbars", "--user-data-dir=" + profile,
		"--print-to-pdf=" + staged, url,
	}
	if err := commandSuccessWithin(90*time.Second, browser, browserArgs...); err != nil {
		return fmt.Errorf("PDF rendering failed: %w", err)
	}
	if err := waitForStableFile(staged, 10*time.Second); err != nil {
		return err
	}
	if _, err := pdfcpuJSON("validate", staged); err != nil {
		return fmt.Errorf("generated PDF failed validation: %w", err)
	}
	info, err := readPDFInfo(staged, true)
	if err != nil {
		return err
	}
	percentageCheck, err := verifyPercentageText(browser, staged, percentageTokens)
	if err != nil {
		return err
	}
	if missing := percentageCheck["missingTokens"].([]string); len(missing) > 0 {
		return fmt.Errorf("generated PDF changed percentage display text; missing tokens: %s", strings.Join(missing, ", "))
	}
	if err := replaceOutput(staged, target, force); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "export", "source": source, "output": target,
		"sourceFormat": strings.TrimPrefix(ext, "."), "pageCount": info.PageCount,
		"editableSourcePreserved": true,
		"semanticChecks":          result{"percentageDisplayText": percentageCheck},
	})
	return nil
}

func renderPDFCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New("usage: officepdf render <input.pdf> --out-dir <directory> [--browser path] [--pages 1,3-5] [--scale 1.5]")
	}
	outDir := opts["out-dir"]
	if outDir == "" {
		return errors.New("--out-dir is required")
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	if strings.ToLower(filepath.Ext(input)) != ".pdf" {
		return errors.New("render input must be a PDF")
	}
	browser := findBrowser(opts["browser"])
	if browser == "" {
		return errors.New("a supported Chromium browser was not found; install Edge, Chrome, or Chromium, or pass --browser")
	}
	info, err := readPDFInfo(input, false)
	if err != nil {
		return err
	}
	pages, err := selectedPageNumbers(opts["pages"], info.PageCount)
	if err != nil {
		return err
	}
	scale := 1.5
	if opts["scale"] != "" {
		scale, err = strconv.ParseFloat(opts["scale"], 64)
		if err != nil || scale < 0.5 || scale > 4 {
			return errors.New("--scale must be between 0.5 and 4")
		}
	}
	absoluteOut, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absoluteOut, 0o755); err != nil {
		return err
	}
	paths, err := renderPDF(input, absoluteOut, browser, info, pages, scale)
	if err != nil {
		return err
	}
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "render", "input": input, "pageCount": info.PageCount,
		"renderedPages": pages, "outputs": paths,
	})
	return nil
}

func checkPDF(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New("usage: officepdf check <input.pdf> --out-dir <directory> [--source source.xlsx|source.pptx] [--officecli path] [--browser path]")
	}
	outDir := opts["out-dir"]
	if outDir == "" {
		return errors.New("--out-dir is required")
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	if _, err := pdfcpuJSON("validate", input); err != nil {
		return err
	}
	info, err := readPDFInfo(input, true)
	if err != nil {
		return err
	}
	browser := findBrowser(opts["browser"])
	if browser == "" {
		return errors.New("a supported Chromium browser is required for PDF visual inspection")
	}
	absoluteOut, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absoluteOut, 0o755); err != nil {
		return err
	}
	pages, err := selectedPageNumbers("", info.PageCount)
	if err != nil {
		return err
	}
	paths, err := renderPDF(input, absoluteOut, browser, info, pages, 1.5)
	if err != nil {
		return err
	}
	inspections := make([]pageInspection, 0, len(paths))
	blankPages := []int{}
	edgePages := []int{}
	sparseLayoutPages := []int{}
	underusedLowerPagePages := []int{}
	for index, path := range paths {
		inspection, err := inspectPNG(path, pages[index])
		if err != nil {
			return err
		}
		inspections = append(inspections, inspection)
		if inspection.Blank {
			blankPages = append(blankPages, inspection.Page)
		}
		if inspection.ContentTouchesEdge {
			edgePages = append(edgePages, inspection.Page)
		}
		if inspection.SparseLayout {
			sparseLayoutPages = append(sparseLayoutPages, inspection.Page)
		}
		if inspection.UnderusedLowerPage {
			underusedLowerPagePages = append(underusedLowerPagePages, inspection.Page)
		}
	}
	unembedded := unembeddedFontRisks(info.Fonts)
	mixedSizes := hasMixedPageSizes(info.PageSizes)
	percentageCheck := result{"performed": false, "passed": true, "reason": "source-not-provided", "expectedTokens": []string{}, "missingTokens": []string{}}
	sourceLayoutCheck := result{"performed": false, "passed": true, "reason": "source-not-provided", "issues": []officeVisualGeometryIssue{}}
	sourceIsSpreadsheet := false
	if sourceOption := strings.TrimSpace(opts["source"]); sourceOption != "" {
		source, err := absoluteExistingFile(sourceOption)
		if err != nil {
			return err
		}
		extension := strings.ToLower(filepath.Ext(source))
		sourceIsSpreadsheet = extension == ".xlsx"
		if extension == ".pptx" {
			officecli := findOfficeCLI(opts["officecli"])
			if officecli == "" {
				return errors.New("Office document runtime was not found; pass --officecli for editable presentation geometry checks")
			}
			layoutIssues, layoutErr := inspectOfficePresentationGeometry(officecli, source)
			if layoutErr != nil {
				return layoutErr
			}
			sourceLayoutCheck = result{"performed": true, "passed": len(layoutIssues) == 0, "issues": layoutIssues}
			percentageCheck = result{"performed": false, "passed": true, "reason": "source-format-has-no-percentage-contract", "expectedTokens": []string{}, "missingTokens": []string{}}
		} else if extension != ".xlsx" {
			percentageCheck = result{"performed": false, "passed": true, "reason": "source-format-has-no-percentage-contract", "expectedTokens": []string{}, "missingTokens": []string{}}
		} else {
			officecli := findOfficeCLI(opts["officecli"])
			if officecli == "" {
				return errors.New("Office document runtime was not found; pass the package-relative --officecli path for source semantic checks")
			}
			temporary, err := os.MkdirTemp("", "officepdf-source-check-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(temporary)
			htmlPath := filepath.Join(temporary, "source.html")
			if err := commandSuccess(officecli, "view", source, "html", "-o", htmlPath); err != nil {
				return fmt.Errorf("Office source preview generation failed: %w", err)
			}
			expectedTokens, err := xlsxPercentageTokensFromHTML(htmlPath, extension)
			if err != nil {
				return err
			}
			percentageCheck, err = verifyPercentageText(browser, input, expectedTokens)
			if err != nil {
				return err
			}
		}
	}
	percentagePassed, _ := percentageCheck["passed"].(bool)
	sourceLayoutPassed, _ := sourceLayoutCheck["passed"].(bool)
	allowMixedSizes := opts["allow-mixed-page-sizes"] == "true"
	effectiveSparseLayoutPages := sparseLayoutPages
	if sourceIsSpreadsheet {
		seen := map[int]bool{}
		effectiveSparseLayoutPages = []int{}
		for _, page := range append(append([]int{}, sparseLayoutPages...), underusedLowerPagePages...) {
			if !seen[page] {
				seen[page] = true
				effectiveSparseLayoutPages = append(effectiveSparseLayoutPages, page)
			}
		}
		sort.Ints(effectiveSparseLayoutPages)
	}
	// A known sparse page is a delivery defect regardless of which Office
	// format produced the PDF.  The project gate has always treated it that
	// way; keeping the standalone command spreadsheet-only let callers obtain
	// a contradictory passed=true receipt for the exact PDF rejected by an
	// OfficeProject.  Intentionally airy presentation pages must be declared in
	// the project contract and checked there, not inferred by this standalone
	// safety command.
	passed := len(blankPages) == 0 && len(edgePages) == 0 && len(unembedded) == 0 && percentagePassed && sourceLayoutPassed &&
		len(effectiveSparseLayoutPages) == 0 && (!mixedSizes || allowMixedSizes)
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "check", "input": input, "passed": passed,
		"pageCount": info.PageCount, "pageSizes": info.PageSizes, "mixedPageSizes": mixedSizes,
		"mixedPageSizesAllowed": allowMixedSizes,
		"blankPages":            blankPages, "contentTouchesEdgePages": edgePages,
		"sparseLayoutPages":       effectiveSparseLayoutPages,
		"underusedLowerPagePages": underusedLowerPagePages,
		"unembeddedFontRisks":     unembedded, "pages": inspections, "renders": paths,
		"semanticChecks": result{"percentageDisplayText": percentageCheck, "editableSourceLayout": sourceLayoutCheck},
		"notes": []string{
			"contentTouchesEdge is a raster warning for possible clipping and requires visual confirmation",
			"unembedded base-14 PDF fonts and self-contained Type3 glyph programs are not reported as missing-font risks",
			"mixed page sizes fail delivery checks unless --allow-mixed-page-sizes is explicitly selected for an intentional mixed-format package",
		},
	})
	return nil
}

func runPDFOperation(operation string, args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	force := opts["force"] == "true"
	var pdfArgs []string
	var output string
	var outputDirectory string
	var splitBefore map[string]fileState
	switch operation {
	case "merge":
		output = opts["out"]
		if output == "" || len(positional) < 2 {
			return errors.New("usage: officepdf merge --out <output.pdf> <input1.pdf> <input2.pdf>...")
		}
		pdfArgs = append([]string{"merge", output}, positional...)
	case "split":
		if len(positional) != 1 || opts["out-dir"] == "" {
			return errors.New("usage: officepdf split <input.pdf> --out-dir <directory> [--span N]")
		}
		span := opts["span"]
		if span == "" {
			span = "1"
		}
		spanValue, err := strconv.Atoi(span)
		if err != nil || spanValue < 1 {
			return errors.New("--span must be a positive integer")
		}
		absoluteDirectory, err := filepath.Abs(opts["out-dir"])
		if err != nil {
			return err
		}
		if err := os.MkdirAll(absoluteDirectory, 0o755); err != nil {
			return err
		}
		outputDirectory = absoluteDirectory
		splitBefore, err = snapshotPDFDirectory(absoluteDirectory)
		if err != nil {
			return err
		}
		pdfArgs = []string{"split", positional[0], absoluteDirectory, span}
	case "extract", "reorder":
		output = opts["out"]
		if len(positional) != 1 || output == "" || opts["pages"] == "" {
			return fmt.Errorf("usage: officepdf %s <input.pdf> --out <output.pdf> --pages <selection>", operation)
		}
		pdfArgs = []string{"collect", "-p", opts["pages"], positional[0], output}
	case "delete-pages":
		output = opts["out"]
		if len(positional) != 1 || output == "" || opts["pages"] == "" {
			return errors.New("usage: officepdf delete-pages <input.pdf> --out <output.pdf> --pages <selection>")
		}
		pages, pageCount, err := validateExistingPageSelection(positional[0], opts["pages"])
		if err != nil {
			return err
		}
		if len(pages) == pageCount {
			return errors.New("delete-pages would remove every page; no output was created")
		}
		pdfArgs = []string{"pages", "remove", "-p", opts["pages"], positional[0], output}
	case "rotate":
		output = opts["out"]
		degrees := opts["degrees"]
		if len(positional) != 1 || output == "" || (degrees != "90" && degrees != "180" && degrees != "270" && degrees != "-90") {
			return errors.New("usage: officepdf rotate <input.pdf> --out <output.pdf> --degrees <90|180|270|-90> [--pages selection]")
		}
		if opts["pages"] != "" {
			if _, _, err := validateExistingPageSelection(positional[0], opts["pages"]); err != nil {
				return err
			}
		}
		pdfArgs = []string{"rotate"}
		if opts["pages"] != "" {
			pdfArgs = append(pdfArgs, "-p", opts["pages"])
		}
		pdfArgs = append(pdfArgs, positional[0], degrees, output)
	case "watermark", "page-numbers":
		output = opts["out"]
		if len(positional) != 1 || output == "" {
			return fmt.Errorf("usage: officepdf %s <input.pdf> --out <output.pdf> [--text value] [--position bc] [--pages selection]", operation)
		}
		if opts["pages"] != "" {
			if _, _, err := validateExistingPageSelection(positional[0], opts["pages"]); err != nil {
				return err
			}
		}
		text := opts["text"]
		if operation == "page-numbers" && text == "" {
			text = "%p / %P"
		}
		if text == "" {
			return errors.New("--text is required")
		}
		position := opts["position"]
		if position == "" {
			if operation == "watermark" {
				position = "c"
			} else {
				position = "bc"
			}
		}
		points := opts["font-size"]
		if points == "" {
			if operation == "watermark" {
				points = "32"
			} else {
				points = "10"
			}
		}
		opacity := opts["opacity"]
		if opacity == "" {
			if operation == "watermark" {
				// 0.35 still looked like a faint outline on dark blue/purple
				// presentation pages. Keep the dual light/dark treatment and use
				// a delivery-safe default that remains readable without obscuring
				// the source content.
				opacity = "0.55"
			} else {
				opacity = "0.85"
			}
		}
		rotation := "0"
		if operation == "watermark" {
			rotation = "45"
		}
		if operation == "watermark" {
			return applyDualToneWatermark(positional[0], output, text, position, points, opacity, opts["pages"], force)
		}
		desc := fmt.Sprintf("font:%s, pos:%s, points:%s, rot:%s, op:%s, scale:1 abs", pdfTextFont, position, points, rotation, opacity)
		pdfArgs = []string{"stamp", "add", "--mode", "text"}
		if opts["pages"] != "" {
			pdfArgs = append(pdfArgs, "-p", opts["pages"])
		}
		pdfArgs = append(pdfArgs, text, desc, positional[0], output)
	case "header-footer":
		output = opts["out"]
		if len(positional) != 1 || output == "" || (opts["header"] == "" && opts["footer"] == "") {
			return errors.New("usage: officepdf header-footer <input.pdf> --out <output.pdf> [--header text] [--footer text]")
		}
		return applyHeaderFooter(positional[0], output, opts, force)
	case "images-to-pdf":
		output = opts["out"]
		if output == "" || len(positional) == 0 {
			return errors.New("usage: officepdf images-to-pdf --out <output.pdf> <image1> <image2>...")
		}
		description := opts["layout"]
		if description == "" {
			description = "pos:full"
		}
		pdfArgs = append([]string{"import", description, output}, positional...)
	case "validate":
		if len(positional) != 1 {
			return errors.New("usage: officepdf validate <input.pdf>")
		}
		pdfArgs = []string{"validate", positional[0]}
	case "info":
		if len(positional) != 1 {
			return errors.New("usage: officepdf info <input.pdf>")
		}
		info, err := readPDFInfo(positional[0], true)
		if err != nil {
			return err
		}
		writeJSON(os.Stdout, result{"ok": true, "operation": "info", "info": info})
		return nil
	}
	if output != "" {
		absolute, err := absoluteOutputFile(output, ".pdf")
		if err != nil {
			return err
		}
		if err := refuseExisting(absolute, force); err != nil {
			return err
		}
		output = absolute
		for index := range pdfArgs {
			if pdfArgs[index] == opts["out"] {
				pdfArgs[index] = output
			}
		}
	}
	if force {
		pdfArgs = append([]string{"--force"}, pdfArgs...)
	}
	stdout, err := pdfcpuJSON(pdfArgs...)
	if err != nil {
		return err
	}
	receipt := result{"ok": true, "operation": operation, "output": output, "engineOutput": strings.TrimSpace(stdout)}
	if outputDirectory != "" {
		splitAfter, err := snapshotPDFDirectory(outputDirectory)
		if err != nil {
			return err
		}
		outputs := changedPDFOutputs(splitBefore, splitAfter)
		if len(outputs) == 0 {
			return errors.New("PDF split completed without producing any discoverable output files")
		}
		receipt["output"] = outputDirectory
		receipt["outputDirectory"] = outputDirectory
		receipt["outputs"] = outputs
		receipt["count"] = len(outputs)
	}
	writeJSON(os.Stdout, receipt)
	return nil
}

func dualToneWatermarkDescriptions(position, points, opacity string) (string, string) {
	base := fmt.Sprintf("font:%s, pos:%s, points:%s, rot:45, op:%s, scale:1 abs", pdfTextFont, position, points, opacity)
	// A one-point dark shadow keeps the watermark readable on white paper;
	// the white foreground remains readable on dark presentation pages. This is
	// more reliable than pdfcpu's fill+stroke rendering, whose stroke can cover
	// most CJK glyph interiors at ordinary watermark sizes.
	return base + ", off:1 -1, mode:0, fillc:#000000", base + ", mode:0, fillc:#FFFFFF"
}

func applyDualToneWatermark(input, output, text, position, points, opacity, pages string, force bool) error {
	absoluteInput, err := absoluteExistingFile(input)
	if err != nil {
		return err
	}
	absoluteOutput, err := absoluteOutputFile(output, ".pdf")
	if err != nil {
		return err
	}
	if err := refuseExisting(absoluteOutput, force); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(absoluteOutput), ".officepdf-watermark-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	shadowPath := filepath.Join(staging, "shadow.pdf")
	finishedPath := filepath.Join(staging, "finished.pdf")
	shadowDescription, foregroundDescription := dualToneWatermarkDescriptions(position, points, opacity)

	stamp := func(description, source, target string) (string, error) {
		args := []string{"stamp", "add", "--mode", "text"}
		if pages != "" {
			args = append(args, "-p", pages)
		}
		args = append(args, text, description, source, target)
		return pdfcpuJSON(args...)
	}
	shadowOutput, err := stamp(shadowDescription, absoluteInput, shadowPath)
	if err != nil {
		return err
	}
	foregroundOutput, err := stamp(foregroundDescription, shadowPath, finishedPath)
	if err != nil {
		return err
	}
	if _, err := pdfcpuJSON("validate", finishedPath); err != nil {
		return fmt.Errorf("watermarked PDF failed validation: %w", err)
	}
	if err := replaceOutput(finishedPath, absoluteOutput, force); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "watermark", "output": absoluteOutput,
		"engineOutput": strings.TrimSpace(shadowOutput + "\n" + foregroundOutput),
	})
	return nil
}

func validateExistingPageSelection(input, selection string) ([]int, int, error) {
	absolute, err := absoluteExistingFile(input)
	if err != nil {
		return nil, 0, err
	}
	info, err := readPDFInfo(absolute, false)
	if err != nil {
		return nil, 0, err
	}
	pages, err := selectedPageNumbers(selection, info.PageCount)
	if err != nil {
		return nil, info.PageCount, err
	}
	return pages, info.PageCount, nil
}

type fileState struct {
	Size       int64
	ModifiedNS int64
}

func snapshotPDFDirectory(directory string) (map[string]fileState, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	files := map[string]fileState{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".pdf") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		files[path] = fileState{Size: info.Size(), ModifiedNS: info.ModTime().UnixNano()}
	}
	return files, nil
}

func changedPDFOutputs(before, after map[string]fileState) []string {
	outputs := []string{}
	for path, state := range after {
		if previous, exists := before[path]; !exists || previous != state {
			outputs = append(outputs, path)
		}
	}
	sort.Strings(outputs)
	return outputs
}

func applyHeaderFooter(input, output string, opts map[string]string, force bool) error {
	absOut, err := absoluteOutputFile(output, ".pdf")
	if err != nil {
		return err
	}
	if err := refuseExisting(absOut, force); err != nil {
		return err
	}
	temporary, err := os.MkdirTemp(filepath.Dir(absOut), ".officepdf-header-footer-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	current := input
	if opts["header"] != "" {
		next := filepath.Join(temporary, "header.pdf")
		args := []string{"stamp", "add", "--mode", "text", opts["header"], "font:" + pdfTextFont + ", pos:tc, points:10, rot:0, op:.85, scale:1 abs", current, next}
		if _, err := pdfcpuJSON(args...); err != nil {
			return err
		}
		current = next
	}
	if opts["footer"] != "" {
		next := filepath.Join(temporary, "footer.pdf")
		args := []string{"stamp", "add", "--mode", "text", opts["footer"], "font:" + pdfTextFont + ", pos:bc, points:10, rot:0, op:.85, scale:1 abs", current, next}
		if _, err := pdfcpuJSON(args...); err != nil {
			return err
		}
		current = next
	}
	staged := filepath.Join(temporary, "final.pdf")
	if err := copyFile(current, staged); err != nil {
		return err
	}
	if err := replaceOutput(staged, absOut, force); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "header-footer", "output": absOut})
	return nil
}

func preparePrintHTML(path, extension string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	html := string(data)
	var styles string
	switch extension {
	case ".pptx":
		width, err := cssDimension(html, "--slide-design-w:")
		if err != nil {
			return err
		}
		height, err := cssDimension(html, "--slide-design-h:")
		if err != nil {
			return err
		}
		styles = fmt.Sprintf(`<style id="officepdf-print">
@page { size: %s %s; margin: 0; }
@media print { html,body{width:%s!important;height:auto!important;margin:0!important;overflow:visible!important;background:white!important;display:block!important} body{-webkit-print-color-adjust:exact!important;print-color-adjust:exact!important}.sidebar,.toggle-zone,.sidebar-toggle,.page-counter,.file-title,.slide-label,.slide-notes{display:none!important}.main{display:block!important;width:%s!important;height:auto!important;margin:0!important;padding:0!important;overflow:visible!important}.slide-container{display:block!important;width:%s!important;height:%s!important;margin:0!important;padding:0!important;break-after:page!important;page-break-after:always!important}.slide-container:last-child{break-after:auto!important;page-break-after:auto!important}.slide-wrapper{display:block!important;width:%s!important;height:%s!important}.slide{width:%s!important;height:%s!important;transform:none!important;box-shadow:none!important;border-radius:0!important} }
</style>`, width, height, width, width, width, height, width, height, width, height)
	case ".docx":
		width, height, err := docxPageDimensions(html)
		if err != nil {
			return err
		}
		styles = fmt.Sprintf(`<style id="officepdf-print">
@page { size: %s %s; margin: 0; }
@media print { html,body{margin:0!important;padding:0!important;background:white!important;overflow:visible!important;height:auto!important}.toolbar,.file-title,.controls{display:none!important}.page-wrapper{display:block!important;margin:0!important;padding:0!important;break-after:page!important;page-break-after:always!important;width:%s!important}.page-wrapper:last-child{break-after:auto!important;page-break-after:auto!important}.page{width:%s!important;min-height:%s!important;box-shadow:none!important;border-radius:0!important;overflow:visible!important;transform:none!important;-webkit-print-color-adjust:exact!important;print-color-adjust:exact!important} }
</style>`, width, height, width, width, height)
	case ".xlsx":
		styles = `<style id="officepdf-print">
@page { size: A4 landscape; margin: 8mm; }
@media print { html,body{display:block!important;height:auto!important;min-height:0!important;margin:0!important;padding:0!important;background:white!important;overflow:visible!important}.file-title,.sheet-tabs{display:none!important}.sheet-slider{display:block!important;overflow:visible!important;height:auto!important}.sheet-content,.sheet-content.active{display:block!important;overflow:visible!important;height:auto!important;min-height:0!important;break-after:page!important;page-break-after:always!important}.sheet-content:last-of-type{break-after:auto!important;page-break-after:auto!important}.table-wrapper{display:block!important;overflow:visible!important;height:auto!important;width:100%!important}.col-header,.row-header{position:static!important}table{width:100%!important;max-width:100%!important;table-layout:auto!important;-webkit-print-color-adjust:exact!important;print-color-adjust:exact!important}td{max-width:none!important;white-space:normal!important;overflow-wrap:anywhere!important;word-break:normal!important} }
</style>`
	default:
		return fmt.Errorf("unsupported Office extension: %s", extension)
	}
	if !strings.Contains(html, "</head>") {
		return errors.New("Office preview has no closing head element")
	}
	updated := strings.Replace(html, "</head>", styles+"\n</head>", 1)
	return os.WriteFile(path, []byte(updated), 0o600)
}

func xlsxPercentageTokensFromHTML(path, extension string) ([]string, error) {
	if extension != ".xlsx" {
		return []string{}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	tokens := []string{}
	for _, match := range xlsxTableCellPattern.FindAllStringSubmatch(string(data), -1) {
		visible := stdhtml.UnescapeString(htmlElementPattern.ReplaceAllString(match[1], " "))
		for _, token := range percentagePattern.FindAllString(visible, -1) {
			tokens = append(tokens, normalizePercentageToken(token))
		}
	}
	sort.Strings(tokens)
	return tokens, nil
}

func normalizePercentageToken(value string) string {
	replacer := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "", "\u00a0", "")
	return replacer.Replace(strings.TrimSpace(value))
}

func verifyPercentageText(browser, pdfPath string, expected []string) (result, error) {
	check := result{
		"performed":      true,
		"passed":         true,
		"expectedTokens": append([]string{}, expected...),
		"actualTokens":   []string{},
		"missingTokens":  []string{},
	}
	if len(expected) == 0 {
		return check, nil
	}
	text, err := extractPDFText(browser, pdfPath)
	if err != nil {
		return nil, fmt.Errorf("PDF percentage semantic extraction failed: %w", err)
	}
	actual := []string{}
	for _, token := range percentagePattern.FindAllString(text, -1) {
		actual = append(actual, normalizePercentageToken(token))
	}
	sort.Strings(actual)
	remaining := map[string]int{}
	for _, token := range actual {
		remaining[token]++
	}
	missing := []string{}
	for _, token := range expected {
		if remaining[token] > 0 {
			remaining[token]--
		} else {
			missing = append(missing, token)
		}
	}
	check["actualTokens"] = actual
	check["missingTokens"] = missing
	check["passed"] = len(missing) == 0
	return check, nil
}

const renderBrowserRecycleBatchSize = 16

func boundedBrowserAllocatorOptions(browser, profile string, extra ...chromedp.ExecAllocatorOption) []chromedp.ExecAllocatorOption {
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts,
		chromedp.ExecPath(browser),
		chromedp.UserDataDir(profile),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Headless,
		chromedp.DisableGPU,
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-background-mode", true),
		chromedp.Flag("js-flags", "--max-old-space-size=512"),
	)
	return append(opts, extra...)
}

func extractPDFText(browser, input string) (string, error) {
	pages, err := extractPDFPageTexts(browser, input)
	if err != nil {
		return "", err
	}
	return strings.Join(pages, "\n"), nil
}

func extractPDFPageTexts(browser, input string) ([]string, error) {
	extracted, totalPages, err := extractPDFPageTextsForPages(browser, input, nil)
	if err != nil {
		return nil, err
	}
	pages := make([]string, totalPages)
	for pageNum, text := range extracted {
		if pageNum >= 1 && pageNum <= totalPages {
			pages[pageNum-1] = text
		}
	}
	return pages, nil
}

// extractPDFPageTextsForPages extracts text via PDF.js for either all pages
// (when selectedPages is nil) or only the requested 1-based page numbers.
// Passing an explicit empty non-nil slice returns immediately without spawning Chromium.
func extractPDFPageTextsForPages(browser, input string, selectedPages []int) (map[int]string, int, error) {
	if selectedPages != nil && len(selectedPages) == 0 {
		return map[int]string{}, 0, nil
	}
	pdfjs, err := embeddedFiles.ReadFile("embed/pdf.min.mjs")
	if err != nil {
		return nil, 0, err
	}
	worker, err := embeddedFiles.ReadFile("embed/pdf.worker.min.mjs")
	if err != nil {
		return nil, 0, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/pdf.mjs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(pdfjs)
	})
	mux.HandleFunc("/pdf.worker.mjs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(worker)
	})
	mux.HandleFunc("/document.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		http.ServeFile(w, r, input)
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, renderTextExtractionHTML(selectedPages))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	profile, err := os.MkdirTemp("", "officepdf-text-profile-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(profile)
	allocatorOptions := boundedBrowserAllocatorOptions(browser, profile)
	allocatorContext, cancelAllocator := chromedp.NewExecAllocator(context.Background(), allocatorOptions...)
	defer cancelAllocator()
	browserContext, cancelBrowser := chromedp.NewContext(allocatorContext)
	defer cancelBrowser()
	deadlineContext, cancelDeadline := context.WithTimeout(browserContext, 90*time.Second)
	defer cancelDeadline()
	pageURL := "http://" + listener.Addr().String() + "/text"
	var payload struct {
		NumPages int            `json:"numPages"`
		Pages    map[int]string `json:"pages"`
		Error    string         `json:"error"`
	}
	err = chromedp.Run(deadlineContext,
		chromedp.Navigate(pageURL),
		chromedp.Poll(`document.documentElement.dataset.ready === "true" || Boolean(document.documentElement.dataset.error)`, nil,
			chromedp.WithPollingInterval(100*time.Millisecond), chromedp.WithPollingTimeout(85*time.Second)),
		chromedp.Evaluate(`({numPages: window.__officepdfNumPages || 0, pages: window.__officepdfPageMap || {}, error: document.documentElement.dataset.error || ""})`, &payload),
	)
	if err != nil {
		var rendererError string
		_ = chromedp.Run(browserContext, chromedp.Evaluate(`document.documentElement.dataset.error || ""`, &rendererError))
		if rendererError != "" {
			return nil, 0, fmt.Errorf("PDF.js text extraction failed: %s", rendererError)
		}
		return nil, 0, err
	}
	if payload.Error != "" {
		return nil, 0, fmt.Errorf("PDF.js text extraction failed: %s", payload.Error)
	}
	if payload.Pages == nil {
		payload.Pages = map[int]string{}
	}
	return payload.Pages, payload.NumPages, nil
}

func renderTextExtractionHTML(selectedPages []int) string {
	filterJSON := "null"
	if len(selectedPages) > 0 {
		raw, err := json.Marshal(selectedPages)
		if err == nil {
			filterJSON = string(raw)
		}
	}
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"></head><body><script type="module">(async()=>{let pdf=null;try{const pdfjsLib=await import('/pdf.mjs');pdfjsLib.GlobalWorkerOptions.workerSrc='/pdf.worker.mjs';const loadingTask=pdfjsLib.getDocument({url:'/document.pdf',disableAutoFetch:true,disableStream:false,disableFontFace:true,isOffscreenCanvasSupported:false,maxImageSize:1});pdf=await loadingTask.promise;const selected=%s;const targets=Array.isArray(selected)?selected.filter(n=>Number.isInteger(n)&&n>=1&&n<=pdf.numPages):Array.from({length:pdf.numPages},(_,i)=>i+1);const pageMap={};let processed=0;for(const pageNumber of targets){const page=await pdf.getPage(pageNumber);try{const content=await page.getTextContent();pageMap[pageNumber]=content.items.map(item=>typeof item.str==='string'?item.str:'').join(' ');}finally{page.cleanup();}processed+=1;if(processed%%16===0){await pdf.cleanup();}}window.__officepdfNumPages=pdf.numPages;window.__officepdfPageMap=pageMap;document.documentElement.dataset.ready='true';}catch(error){document.documentElement.dataset.error=String(error&&error.stack||error);}finally{if(pdf){try{await pdf.destroy();}catch(_){}}}})();</script></body></html>`, filterJSON)
}

func renderPDF(input, outDir, browser string, info pdfInfo, pages []int, scale float64) ([]string, error) {
	if len(pages) == 0 {
		return []string{}, nil
	}
	pdfjs, err := embeddedFiles.ReadFile("embed/pdf.min.mjs")
	if err != nil {
		return nil, err
	}
	worker, err := embeddedFiles.ReadFile("embed/pdf.worker.min.mjs")
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/pdf.mjs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(pdfjs)
	})
	mux.HandleFunc("/pdf.worker.mjs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(worker)
	})
	mux.HandleFunc("/document.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		http.ServeFile(w, r, input)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, renderPageHTML(r.URL.Query().Get("page"), r.URL.Query().Get("scale")))
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()
	baseURL := "http://" + listener.Addr().String()
	paths := make([]string, 0, len(pages))
	viewportSize := maxPageSize(info.PageSizes)
	width := maxInt(320, int(viewportSize.Width*scale+0.5))
	height := maxInt(320, int(viewportSize.Height*scale+0.5))
	for start := 0; start < len(pages); start += renderBrowserRecycleBatchSize {
		end := minInt(len(pages), start+renderBrowserRecycleBatchSize)
		batch := pages[start:end]
		profile, err := os.MkdirTemp("", "officepdf-render-profile-")
		if err != nil {
			return nil, err
		}
		batchPaths, renderErr := renderBrowserPageBatch(browser, profile, baseURL, outDir, batch, scale, width, height)
		_ = os.RemoveAll(profile)
		if renderErr != nil {
			return nil, renderErr
		}
		paths = append(paths, batchPaths...)
	}
	return paths, nil
}

func renderBrowserPageBatch(browser, profile, baseURL, outDir string, pages []int, scale float64, width, height int) ([]string, error) {
	allocatorOptions := boundedBrowserAllocatorOptions(
		browser,
		profile,
		chromedp.Flag("hide-scrollbars", true),
		chromedp.WindowSize(width, height),
	)
	allocatorContext, cancelAllocator := chromedp.NewExecAllocator(context.Background(), allocatorOptions...)
	defer cancelAllocator()
	browserContext, cancelBrowser := chromedp.NewContext(allocatorContext)
	defer cancelBrowser()
	// Start the browser on the parent browserContext so per-page tab timeouts
	// never cancel the shared browser process.
	if err := chromedp.Run(browserContext); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(pages))
	for _, page := range pages {
		output := filepath.Join(outDir, fmt.Sprintf("page-%03d.png", page))
		pageURL := fmt.Sprintf("%s/page?page=%d&scale=%s", baseURL, page, strconv.FormatFloat(scale, 'f', 2, 64))
		if err := renderPageInTab(browserContext, pageURL, output, width, height); err != nil {
			return nil, fmt.Errorf("page %d render failed: %w", page, err)
		}
		if err := waitForStableFile(output, 5*time.Second); err != nil {
			return nil, err
		}
		paths = append(paths, output)
	}
	return paths, nil
}

func renderPageInTab(browserContext context.Context, pageURL, output string, width, height int) error {
	tabContext, cancelTab := chromedp.NewContext(browserContext)
	defer cancelTab()
	deadlineContext, cancelDeadline := context.WithTimeout(tabContext, 30*time.Second)
	defer cancelDeadline()
	var screenshot []byte
	var rendererError string
	err := chromedp.Run(deadlineContext,
		chromedp.EmulateViewport(int64(width), int64(height)),
		chromedp.Navigate(pageURL),
		chromedp.Poll(`document.documentElement.dataset.ready === "true" || Boolean(document.documentElement.dataset.error)`, nil,
			chromedp.WithPollingInterval(100*time.Millisecond), chromedp.WithPollingTimeout(25*time.Second)),
		chromedp.Evaluate(`document.documentElement.dataset.error || ""`, &rendererError),
	)
	if err != nil {
		if rendererError != "" {
			return fmt.Errorf("PDF.js render failed: %s", rendererError)
		}
		return err
	}
	if rendererError != "" {
		return fmt.Errorf("PDF.js render failed: %s", rendererError)
	}
	if err := chromedp.Run(deadlineContext,
		chromedp.Screenshot("#page", &screenshot, chromedp.NodeVisible, chromedp.ByID),
	); err != nil {
		return err
	}
	if len(screenshot) == 0 {
		return errors.New("browser returned an empty screenshot")
	}
	return os.WriteFile(output, screenshot, 0o600)
}

func renderPageHTML(page, scale string) string {
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><style>html,body{margin:0;padding:0;overflow:hidden;background:#ff00ff}canvas{display:block}</style></head><body><canvas id="page"></canvas><script type="module">(async()=>{let pdf=null;try{const pdfjsLib=await import('/pdf.mjs');pdfjsLib.GlobalWorkerOptions.workerSrc='/pdf.worker.mjs';pdf=await pdfjsLib.getDocument({url:'/document.pdf',disableAutoFetch:true,disableStream:false}).promise;const p=await pdf.getPage(%s);try{const viewport=p.getViewport({scale:%s});const canvas=document.getElementById('page');canvas.width=Math.ceil(viewport.width);canvas.height=Math.ceil(viewport.height);await p.render({canvasContext:canvas.getContext('2d',{alpha:false}),viewport}).promise;}finally{p.cleanup();}document.body.style.background='#fff';document.documentElement.dataset.ready='true';}catch(error){document.documentElement.dataset.error=String(error&&error.stack||error);document.body.textContent=String(error&&error.stack||error);}finally{if(pdf){try{await pdf.destroy();}catch(_){}}}})();</script></body></html>`, page, scale)
}

func inspectPNG(path string, page int) (pageInspection, error) {
	file, err := os.Open(path)
	if err != nil {
		return pageInspection{}, err
	}
	defer file.Close()
	img, _, err := image.Decode(file)
	if err != nil {
		return pageInspection{}, err
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width == 0 || height == 0 {
		return pageInspection{}, errors.New("rendered page has zero dimensions")
	}
	background, hasUniformBackground := dominantPageBackground(img)
	nonWhite := 0
	layoutInk := 0
	magenta := 0
	minX, maxX, minY, maxY := width, -1, height, -1
	edgeBand := maxInt(2, minInt(width, height)/200)
	rowLayoutInk := make([]int, height)
	columnLayoutInk := make([]int, width)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r > 0xf000 && g < 0x1000 && b > 0xf000 {
				magenta++
			}
			if r < 0xfafa || g < 0xfafa || b < 0xfafa {
				nonWhite++
			}
			isLayoutInk := r < 0xfafa || g < 0xfafa || b < 0xfafa
			if hasUniformBackground {
				isLayoutInk = maxUint8Distance(uint8(r>>8), uint8(g>>8), uint8(b>>8), background) > 24
			}
			if isLayoutInk {
				layoutInk++
				rowLayoutInk[y-bounds.Min.Y]++
				columnLayoutInk[x-bounds.Min.X]++
				if x-bounds.Min.X < minX {
					minX = x - bounds.Min.X
				}
				if x-bounds.Min.X > maxX {
					maxX = x - bounds.Min.X
				}
				if y-bounds.Min.Y < minY {
					minY = y - bounds.Min.Y
				}
				if y-bounds.Min.Y > maxY {
					maxY = y - bounds.Min.Y
				}
			}
		}
	}
	total := width * height
	if float64(magenta)/float64(total) > 0.01 {
		return pageInspection{}, errors.New("PDF page renderer did not complete before screenshot capture")
	}
	nonWhiteRatio := float64(nonWhite) / float64(total)
	layoutInkRatio := float64(layoutInk) / float64(total)
	topDecoration := broadTrimBandDepth(rowLayoutInk, width, false)
	bottomDecoration := maxInt(
		broadTrimBandDepth(rowLayoutInk, width, true),
		isolatedTrimDecorationDepth(rowLayoutInk, width, true),
	)
	leftDecoration := broadTrimBandDepth(columnLayoutInk, height, false)
	rightDecoration := broadTrimBandDepth(columnLayoutInk, height, true)
	edgeLayoutInk := 0
	effectiveLayoutInk := 0
	lowerHalfLayoutInk := 0
	bottomQuarterLayoutInk := 0
	effectiveMinX, effectiveMaxX := width, -1
	effectiveMinY := height
	effectiveMaxY := -1
	innerTop := topDecoration
	innerBottom := height - bottomDecoration
	innerHeight := maxInt(1, innerBottom-innerTop)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			isLayoutInk := r < 0xfafa || g < 0xfafa || b < 0xfafa
			if hasUniformBackground {
				isLayoutInk = maxUint8Distance(uint8(r>>8), uint8(g>>8), uint8(b>>8), background) > 24
			}
			if !isLayoutInk {
				continue
			}
			relativeX, relativeY := x-bounds.Min.X, y-bounds.Min.Y
			if relativeY < topDecoration || height-1-relativeY < bottomDecoration || relativeX < leftDecoration || width-1-relativeX < rightDecoration {
				continue
			}
			effectiveLayoutInk++
			if relativeX < effectiveMinX {
				effectiveMinX = relativeX
			}
			if relativeX > effectiveMaxX {
				effectiveMaxX = relativeX
			}
			if relativeY < effectiveMinY {
				effectiveMinY = relativeY
			}
			if relativeY > effectiveMaxY {
				effectiveMaxY = relativeY
			}
			if relativeY >= innerTop+innerHeight/2 {
				lowerHalfLayoutInk++
			}
			if relativeY >= innerTop+(innerHeight*3)/4 {
				bottomQuarterLayoutInk++
			}
			if relativeX < edgeBand || width-1-relativeX < edgeBand || relativeY < edgeBand || height-1-relativeY < edgeBand {
				edgeLayoutInk++
			}
		}
	}
	edgeRatio := 0.0
	lowerHalfInkShare := 0.0
	bottomQuarterInkShare := 0.0
	if effectiveLayoutInk > 0 {
		edgeRatio = float64(edgeLayoutInk) / float64(effectiveLayoutInk)
		lowerHalfInkShare = float64(lowerHalfLayoutInk) / float64(effectiveLayoutInk)
		bottomQuarterInkShare = float64(bottomQuarterLayoutInk) / float64(effectiveLayoutInk)
	}
	contentHeightRatio := 0.0
	contentWidthRatio := 0.0
	if effectiveMaxY >= effectiveMinY {
		contentHeightRatio = float64(effectiveMaxY-effectiveMinY+1) / float64(height)
	}
	if effectiveMaxX >= effectiveMinX {
		contentWidthRatio = float64(effectiveMaxX-effectiveMinX+1) / float64(width)
	}
	effectiveLayoutInkRatio := float64(effectiveLayoutInk) / float64(total)
	sparseEdgeFragment := effectiveLayoutInkRatio < 0.04 && contentHeightRatio < 0.15 &&
		(effectiveMaxY < height/5 || effectiveMinY > height*4/5)
	// A spreadsheet detail sheet can contain enough borders and a dark title
	// band to exceed 8% ink while still using only the top third of an A4 page.
	// Bounding-box occupancy is the stronger signal; the relaxed ink ceiling
	// avoids accepting those obviously unfinished print layouts while remaining
	// conservative for deliberately airy presentation/PDF pages.
	effectiveBottomRatio := 0.0
	if effectiveMaxY >= innerTop {
		effectiveBottomRatio = float64(effectiveMaxY-innerTop+1) / float64(innerHeight)
	}
	underusedLowerPage := effectiveLayoutInk > 0 &&
		effectiveBottomRatio < 0.76 && bottomQuarterInkShare < 0.02 &&
		(lowerHalfInkShare < 0.22 || effectiveBottomRatio < 0.72)
	// SparseLayout remains the format-neutral signal. UnderusedLowerPage is a
	// stronger print-layout signal for spreadsheets, but is not by itself a
	// defect in a deliberately centered presentation diagram.
	sparseLayout := !sparseEdgeFragment && effectiveLayoutInkRatio < 0.20 && (contentHeightRatio < 0.58 || contentWidthRatio < 0.55)
	return pageInspection{
		Page: page, WidthPixels: width, HeightPixels: height,
		NonWhiteRatio: roundSix(nonWhiteRatio), EdgeContentRatio: roundSix(edgeRatio),
		Blank:              effectiveLayoutInkRatio < 0.0005 || sparseEdgeFragment,
		SparseEdgeFragment: sparseEdgeFragment,
		ContentWidthRatio:  roundSix(contentWidthRatio), ContentHeightRatio: roundSix(contentHeightRatio),
		LowerHalfInkShare: roundSix(lowerHalfInkShare), BottomQuarterInkShare: roundSix(bottomQuarterInkShare),
		UnderusedLowerPage: underusedLowerPage,
		SparseLayout:       sparseLayout,
		// Dense full-bleed pages (common for presentation backgrounds) are not
		// clipping evidence. Sparse foreground marks touching the trim edge are.
		ContentTouchesEdge: edgeLayoutInk > 8 && edgeRatio > 0.001 && layoutInkRatio < 0.5,
	}, nil
}

type pageBackground struct {
	red   uint8
	green uint8
	blue  uint8
}

type pageBackgroundBucket struct {
	count int
	red   uint64
	green uint64
	blue  uint64
}

// dominantPageBackground identifies flat page fills independently from real
// foreground content. Without this pass a colored sheet background makes an
// almost-empty print page look dense and lets sparse layouts pass inspection.
// Photographic or gradient pages do not have a dominant bucket and therefore
// keep the conservative legacy non-white behavior.
func dominantPageBackground(img image.Image) (pageBackground, bool) {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	stepX := maxInt(1, width/250)
	stepY := maxInt(1, height/250)
	buckets := map[uint16]*pageBackgroundBucket{}
	samples := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y += stepY {
		for x := bounds.Min.X; x < bounds.Max.X; x += stepX {
			r, g, b, _ := img.At(x, y).RGBA()
			r8, g8, b8 := uint8(r>>8), uint8(g>>8), uint8(b>>8)
			key := uint16(r8>>3)<<10 | uint16(g8>>3)<<5 | uint16(b8>>3)
			bucket := buckets[key]
			if bucket == nil {
				bucket = &pageBackgroundBucket{}
				buckets[key] = bucket
			}
			bucket.count++
			bucket.red += uint64(r8)
			bucket.green += uint64(g8)
			bucket.blue += uint64(b8)
			samples++
		}
	}
	var dominant *pageBackgroundBucket
	for _, bucket := range buckets {
		if dominant == nil || bucket.count > dominant.count {
			dominant = bucket
		}
	}
	if dominant == nil || samples == 0 || float64(dominant.count)/float64(samples) < 0.45 {
		return pageBackground{}, false
	}
	return pageBackground{
		red:   uint8(dominant.red / uint64(dominant.count)),
		green: uint8(dominant.green / uint64(dominant.count)),
		blue:  uint8(dominant.blue / uint64(dominant.count)),
	}, true
}

func maxUint8Distance(red, green, blue uint8, background pageBackground) int {
	distance := func(left, right uint8) int {
		if left > right {
			return int(left - right)
		}
		return int(right - left)
	}
	return maxInt(distance(red, background.red), maxInt(distance(green, background.green), distance(blue, background.blue)))
}

// broadTrimBandDepth identifies a contiguous decorative strip that covers
// most of each row/column at the trim edge. Brand bars and full-width dividers
// are deliberate; a short text glyph or table rule touching the trim remains
// clipping evidence.
func broadTrimBandDepth(ink []int, span int, reverse bool) int {
	if span <= 0 || len(ink) == 0 {
		return 0
	}
	depth := 0
	for offset := 0; offset < len(ink)/5; offset++ {
		index := offset
		if reverse {
			index = len(ink) - 1 - offset
		}
		if float64(ink[index])/float64(span) < 0.65 {
			break
		}
		depth++
	}
	return depth
}

// isolatedTrimDecorationDepth identifies a small footer-like cluster which is
// separated from the body by a meaningful quiet band. Page numbers, legal
// footers and short source lines must not make an otherwise unfinished lower
// half look occupied. This deliberately remains more conservative than broad
// trim-band detection: it only accepts a shallow, low-coverage cluster and it
// requires whitespace between that cluster and the document body.
func isolatedTrimDecorationDepth(ink []int, span int, reverse bool) int {
	if span <= 0 || len(ink) == 0 {
		return 0
	}
	scanLimit := maxInt(1, len(ink)/5)
	minInk := maxInt(2, span/500)
	minQuiet := maxInt(8, len(ink)/70)
	firstInk, lastInk := -1, -1
	quietRun := 0
	separated := false
	inkSum := 0
	inkRows := 0
	for offset := 0; offset < scanLimit; offset++ {
		index := offset
		if reverse {
			index = len(ink) - 1 - offset
		}
		if ink[index] >= minInk {
			if firstInk < 0 {
				firstInk = offset
			}
			lastInk = offset
			quietRun = 0
			inkSum += ink[index]
			inkRows++
			continue
		}
		if firstInk >= 0 {
			quietRun++
			if quietRun >= minQuiet {
				separated = true
				break
			}
		}
	}
	if firstInk < 0 || lastInk < firstInk || !separated {
		return 0
	}
	clusterHeight := lastInk - firstInk + 1
	depth := lastInk + 1
	if depth > len(ink)/8 || clusterHeight > maxInt(10, len(ink)/14) {
		return 0
	}
	if inkRows == 0 || float64(inkSum)/float64(inkRows*span) >= 0.45 {
		return 0
	}
	return depth
}

type pdfEngine struct {
	Path      string
	ConfigDir string
}

func pdfcpuJSON(args ...string) (string, error) {
	engine, err := materializePDFEngine()
	if err != nil {
		return "", err
	}
	full := append([]string{"-c", engine.ConfigDir, "-o"}, args...)
	cmd := exec.Command(engine.Path, full...)
	cmd.Env = append(os.Environ(), "PDFCPU_OFFLINE=true")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("PDF engine failed: %s", strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

func materializePDFEngine() (pdfEngine, error) {
	binaryData, err := embeddedFiles.ReadFile("embed/pdfcpu.bin")
	if err != nil {
		return pdfEngine{}, err
	}
	fontData, err := embeddedFiles.ReadFile("embed/NotoSansSC.ttf")
	if err != nil {
		return pdfEngine{}, err
	}
	hasher := sha256.New()
	_, _ = hasher.Write(binaryData)
	_, _ = hasher.Write(fontData)
	digest := hasher.Sum(nil)
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "officepdf", version, hex.EncodeToString(digest[:8]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return pdfEngine{}, err
	}
	name := "pdfcpu"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binaryPath := filepath.Join(dir, name)
	if err := materializeVerifiedFile(binaryPath, binaryData, 0o700); err != nil {
		return pdfEngine{}, fmt.Errorf("PDF engine materialization failed: %w", err)
	}
	fontPath := filepath.Join(dir, "NotoSansSC.ttf")
	if err := materializeVerifiedFile(fontPath, fontData, 0o600); err != nil {
		return pdfEngine{}, fmt.Errorf("PDF font materialization failed: %w", err)
	}
	configDir := filepath.Join(dir, "config")
	if err := installPDFTextFont(binaryPath, configDir, fontPath, fontData); err != nil {
		return pdfEngine{}, err
	}
	return pdfEngine{Path: binaryPath, ConfigDir: configDir}, nil
}

func materializeVerifiedFile(destination string, data []byte, mode fs.FileMode) error {
	expectedDigest := sha256.Sum256(data)
	if existing, err := os.ReadFile(destination); err == nil {
		existingDigest := sha256.Sum256(existing)
		if existingDigest == expectedDigest {
			return nil
		}
		return errors.New("cached file failed integrity verification")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".officepdf-resource-")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temporaryName, mode); err != nil {
		return err
	}
	if err := os.Rename(temporaryName, destination); err != nil {
		return err
	}
	return nil
}

func installPDFTextFont(binaryPath, configDir, fontPath string, fontData []byte) error {
	fontDigest := sha256.Sum256(fontData)
	expectedMarker := hex.EncodeToString(fontDigest[:])
	markerPath := filepath.Join(configDir, "font-installed.sha256")
	if marker, err := os.ReadFile(markerPath); err == nil && strings.TrimSpace(string(marker)) == expectedMarker {
		return nil
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	lockPath := filepath.Join(configDir, "font-install.lock")
	deadline := time.Now().Add(30 * time.Second)
	for {
		lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = lock.Close()
			defer os.Remove(lockPath)
			if marker, readErr := os.ReadFile(markerPath); readErr == nil && strings.TrimSpace(string(marker)) == expectedMarker {
				return nil
			}
			cmd := exec.Command(binaryPath, "-c", configDir, "-o", "fonts", "install", fontPath)
			cmd.Env = append(os.Environ(), "PDFCPU_OFFLINE=true")
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				return fmt.Errorf("PDF Unicode font installation failed: %s", strings.TrimSpace(string(output)))
			}
			list := exec.Command(binaryPath, "-c", configDir, "-o", "fonts", "list")
			list.Env = append(os.Environ(), "PDFCPU_OFFLINE=true")
			listed, listErr := list.CombinedOutput()
			if listErr != nil || !strings.Contains(string(listed), pdfTextFont) {
				return errors.New("PDF Unicode font installation could not be verified")
			}
			temporaryMarker, createErr := os.CreateTemp(configDir, ".font-marker-")
			if createErr != nil {
				return createErr
			}
			temporaryName := temporaryMarker.Name()
			defer os.Remove(temporaryName)
			if _, writeErr := temporaryMarker.WriteString(expectedMarker + "\n"); writeErr != nil {
				temporaryMarker.Close()
				return writeErr
			}
			if closeErr := temporaryMarker.Close(); closeErr != nil {
				return closeErr
			}
			return os.Rename(temporaryName, markerPath)
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for PDF Unicode font initialization")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readPDFInfo(path string, fonts bool) (pdfInfo, error) {
	args := []string{"info", "--json"}
	if fonts {
		args = append(args, "--fonts")
	}
	args = append(args, path)
	output, err := pdfcpuJSON(args...)
	if err != nil {
		return pdfInfo{}, err
	}
	var envelope pdfInfoEnvelope
	if err := json.Unmarshal([]byte(output), &envelope); err != nil {
		return pdfInfo{}, fmt.Errorf("PDF info JSON was invalid: %w", err)
	}
	if len(envelope.Infos) != 1 || envelope.Infos[0].PageCount < 1 {
		return pdfInfo{}, errors.New("PDF info did not report a valid document")
	}
	return envelope.Infos[0], nil
}

func parseOptions(args []string) (map[string]string, []string, error) {
	opts := map[string]string{}
	positionals := []string{}
	boolean := map[string]bool{"force": true, "allow-mixed-page-sizes": true, "confirmed-by-user": true, "events-jsonl": true}
	for index := 0; index < len(args); index++ {
		token := args[index]
		if !strings.HasPrefix(token, "--") {
			positionals = append(positionals, token)
			continue
		}
		name := strings.TrimPrefix(token, "--")
		if name == "" {
			return nil, nil, errors.New("invalid empty option")
		}
		if boolean[name] {
			opts[name] = "true"
			continue
		}
		if index+1 >= len(args) || strings.HasPrefix(args[index+1], "--") {
			return nil, nil, fmt.Errorf("option --%s requires a value", name)
		}
		opts[name] = args[index+1]
		index++
	}
	return opts, positionals, nil
}

func selectedPageNumbers(spec string, pageCount int) ([]int, error) {
	if pageCount < 1 {
		return nil, errors.New("page count must be positive")
	}
	if strings.TrimSpace(spec) == "" {
		pages := make([]int, pageCount)
		for i := range pages {
			pages[i] = i + 1
		}
		return pages, nil
	}
	seen := map[int]bool{}
	pages := []int{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, errors.New("invalid empty page selection")
		}
		if strings.Contains(part, "-") {
			bits := strings.Split(part, "-")
			if len(bits) != 2 {
				return nil, errors.New("invalid page range")
			}
			start, e1 := strconv.Atoi(bits[0])
			end, e2 := strconv.Atoi(bits[1])
			if e1 != nil || e2 != nil || start < 1 || end < start || end > pageCount {
				return nil, fmt.Errorf("invalid page range: %s", part)
			}
			for page := start; page <= end; page++ {
				if !seen[page] {
					seen[page] = true
					pages = append(pages, page)
				}
			}
		} else {
			page, err := strconv.Atoi(part)
			if err != nil || page < 1 || page > pageCount {
				return nil, fmt.Errorf("invalid page number: %s", part)
			}
			if !seen[page] {
				seen[page] = true
				pages = append(pages, page)
			}
		}
	}
	return pages, nil
}

func findOfficeCLI(explicit string) string {
	if explicit != "" {
		return existingExecutable(explicit)
	}
	if value := os.Getenv("OFFICEPDF_OFFICECLI"); value != "" {
		if path := existingExecutable(value); path != "" {
			return path
		}
	}
	if path, err := exec.LookPath("officecli"); err == nil {
		return path
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			if path := existingExecutable(filepath.Join(local, "OfficeCLI", "officecli.exe")); path != "" {
				return path
			}
		}
	}
	return ""
}

func findBrowser(explicit string) string {
	if explicit != "" {
		return existingExecutable(explicit)
	}
	if value := os.Getenv("OFFICEPDF_BROWSER"); value != "" {
		if path := existingExecutable(value); path != "" {
			return path
		}
	}
	for _, name := range []string{"google-chrome", "chrome", "chromium", "chromium-browser", "msedge"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	candidates := []string{}
	switch runtime.GOOS {
	case "windows":
		roots := []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")}
		for _, root := range roots {
			if root == "" {
				continue
			}
			candidates = append(candidates, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
		}
		for _, root := range roots {
			if root == "" {
				continue
			}
			candidates = append(candidates, filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe"))
		}
	case "darwin":
		candidates = append(candidates, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Chromium.app/Contents/MacOS/Chromium")
	}
	for _, path := range candidates {
		if candidate := existingExecutable(path); candidate != "" {
			return candidate
		}
	}
	return ""
}

func commandSuccess(name string, args ...string) error {
	output, err := commandCombinedOutput(name, args...)
	if err != nil {
		return fmt.Errorf("%s: %s", err, strings.TrimSpace(output))
	}
	return nil
}

func commandSuccessWithin(timeout time.Duration, name string, args ...string) error {
	output, err := commandCombinedOutputWithin(timeout, name, args...)
	if err != nil {
		return fmt.Errorf("%s: %s", err, strings.TrimSpace(output))
	}
	return nil
}

func commandCombinedOutputWithin(timeout time.Duration, name string, args ...string) (string, error) {
	deadline, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(deadline, name, args...)
	output, err := cmd.CombinedOutput()
	if errors.Is(deadline.Err(), context.DeadlineExceeded) {
		return string(output), fmt.Errorf("command timed out after %s", timeout)
	}
	return string(output), err
}

func commandCombinedOutput(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	return string(output), err
}

func docxPageDimensions(html string) (string, string, error) {
	marker := `class="page"`
	index := strings.Index(html, marker)
	if index < 0 {
		return "", "", errors.New("Office document preview contains no page")
	}
	remainder := html[index:]
	styleIndex := strings.Index(remainder, `style="`)
	if styleIndex < 0 {
		return "", "", errors.New("Office document preview page has no dimensions")
	}
	style := remainder[styleIndex+7:]
	style = strings.SplitN(style, `"`, 2)[0]
	width := styleValue(style, "width")
	height := styleValue(style, "min-height")
	if !safeCSSDimension(width) || !safeCSSDimension(height) {
		return "", "", errors.New("Office document preview has invalid page dimensions")
	}
	return width, height, nil
}

func cssDimension(html, property string) (string, error) {
	parts := strings.SplitN(html, property, 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("Office preview is missing %s", property)
	}
	value := strings.TrimSpace(strings.SplitN(parts[1], ";", 2)[0])
	if !safeCSSDimension(value) {
		return "", fmt.Errorf("Office preview has invalid %s", property)
	}
	return value, nil
}

func styleValue(style, property string) string {
	for _, declaration := range strings.Split(style, ";") {
		parts := strings.SplitN(declaration, ":", 2)
		if len(parts) == 2 && strings.TrimSpace(parts[0]) == property {
			return strings.TrimSpace(parts[1])
		}
	}
	return ""
}

func safeCSSDimension(value string) bool {
	if !strings.HasSuffix(value, "pt") || len(value) > 20 {
		return false
	}
	number := strings.TrimSuffix(value, "pt")
	if number == "" {
		return false
	}
	for _, character := range number {
		if (character < '0' || character > '9') && character != '.' {
			return false
		}
	}
	parsed, err := strconv.ParseFloat(number, 64)
	return err == nil && parsed > 0 && parsed < 10000
}

func pageSizeFor(sizes []pageSize, page int) pageSize {
	if len(sizes) == 0 {
		return pageSize{Width: 612, Height: 792}
	}
	if len(sizes) == 1 {
		return sizes[0]
	}
	if page-1 < len(sizes) {
		return sizes[page-1]
	}
	return sizes[len(sizes)-1]
}

func maxPageSize(sizes []pageSize) pageSize {
	result := pageSize{Width: 612, Height: 792}
	for _, size := range sizes {
		if size.Width > result.Width {
			result.Width = size.Width
		}
		if size.Height > result.Height {
			result.Height = size.Height
		}
	}
	return result
}

func hasMixedPageSizes(sizes []pageSize) bool {
	if len(sizes) < 2 {
		return false
	}
	first := sizes[0]
	for _, size := range sizes[1:] {
		if abs(size.Width-first.Width) > 0.5 || abs(size.Height-first.Height) > 0.5 {
			return true
		}
	}
	return false
}

func unembeddedFontRisks(fonts []fontInfo) []fontInfo {
	base14 := map[string]bool{"Courier": true, "Courier-Bold": true, "Courier-Oblique": true, "Courier-BoldOblique": true, "Helvetica": true, "Helvetica-Bold": true, "Helvetica-Oblique": true, "Helvetica-BoldOblique": true, "Times-Roman": true, "Times-Bold": true, "Times-Italic": true, "Times-BoldItalic": true, "Symbol": true, "ZapfDingbats": true}
	risks := []fontInfo{}
	for _, font := range fonts {
		name := font.Name
		if plus := strings.Index(name, "+"); plus >= 0 {
			name = name[plus+1:]
		}
		// Type3 glyph programs live inside the PDF object itself. Some PDF
		// inspectors report their Embedded flag as false because there is no
		// separate font file, which is not evidence that text will be missing.
		if !font.Embedded && !base14[name] && !strings.EqualFold(font.Type, "Type3") {
			risks = append(risks, font)
		}
	}
	sort.Slice(risks, func(i, j int) bool { return risks[i].Name < risks[j].Name })
	return risks
}

func availability(path string) result { return result{"available": path != "", "path": path} }
func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
func existingExecutable(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(absolute)
	if err != nil || info.IsDir() {
		return ""
	}
	return absolute
}
func absoluteExistingFile(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("input file is unavailable: %s", absolute)
	}
	return absolute, nil
}
func absoluteOutputFile(path, extension string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if strings.ToLower(filepath.Ext(absolute)) != extension {
		return "", fmt.Errorf("output extension must be %s", extension)
	}
	return absolute, nil
}
func refuseExisting(path string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("output already exists; use --force to replace: %s", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
func samePath(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(aa, bb)
	}
	return aa == bb
}
func fileURL(path string) string {
	value := filepath.ToSlash(path)
	value = strings.ReplaceAll(value, "%", "%25")
	value = strings.ReplaceAll(value, " ", "%20")
	value = strings.ReplaceAll(value, "#", "%23")
	value = strings.ReplaceAll(value, "?", "%3F")
	if runtime.GOOS == "windows" {
		return "file:///" + strings.TrimLeft(value, "/")
	}
	return "file://" + value
}
func waitForStableFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var previous int64 = -1
	stable := 0
	for time.Now().Before(deadline) {
		info, err := os.Stat(path)
		if err == nil && info.Size() > 0 {
			if info.Size() == previous {
				stable++
				if stable >= 2 {
					return nil
				}
			} else {
				stable = 0
				previous = info.Size()
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("output file is missing, empty, or incomplete: %s", path)
}
func replaceOutput(staged, target string, force bool) error {
	if force {
		if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Rename(staged, target)
}
func copyFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
func writeJSON(writer io.Writer, value any) {
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}
func roundSix(value float64) float64 {
	parsed, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'f', 6, 64), 64)
	return parsed
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func abs(value float64) float64 {
	if value < 0 {
		return -value
	}
	return value
}
