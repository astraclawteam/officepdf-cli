package main

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type extractedPDFVisual struct {
	Path          string `json:"path"`
	Page          int    `json:"page"`
	ImageIndex    int    `json:"imageIndex"`
	PixelWidth    int    `json:"pixelWidth"`
	PixelHeight   int    `json:"pixelHeight"`
	Caption       string `json:"caption,omitempty"`
	NearbyText    string `json:"nearbyText,omitempty"`
	SourceLocator string `json:"sourceLocator"`
}

var pdfCaptionPattern = regexp.MustCompile(`(?i)(?:^|[。；;.!?])\s*((?:图|figure|fig\.?)[ \t]*[0-9一二三四五六七八九十]+[^。；;.!?]{0,180})`)

func visualExtractCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || strings.TrimSpace(opts["out-dir"]) == "" {
		return errors.New(commandUsage("visual-extract"))
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(input), ".pdf") {
		return errors.New("visual-extract input must be a PDF")
	}
	maximumImages, maximumBytes := 256, int64(64*1024*1024)
	if opts["max-images"] != "" {
		maximumImages, err = strconv.Atoi(opts["max-images"])
		if err != nil || maximumImages < 1 || maximumImages > 2048 {
			return errors.New("--max-images must be between 1 and 2048")
		}
	}
	if opts["max-total-bytes"] != "" {
		maximumBytes, err = strconv.ParseInt(opts["max-total-bytes"], 10, 64)
		if err != nil || maximumBytes < 1 || maximumBytes > 2*1024*1024*1024 {
			return errors.New("--max-total-bytes must be between 1 and 2147483648")
		}
	}
	outDir, err := filepath.Abs(opts["out-dir"])
	if err != nil {
		return err
	}
	if entries, readErr := os.ReadDir(outDir); readErr == nil && len(entries) > 0 {
		return fmt.Errorf("visual-extract output directory must be new or empty: %s", outDir)
	} else if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	info, err := readPDFInfo(input, false)
	if err != nil {
		return err
	}
	if _, err := pdfcpuJSON("extract", "-m", "image", input, outDir); err != nil {
		return err
	}
	base := regexp.QuoteMeta(strings.TrimSuffix(filepath.Base(input), filepath.Ext(input)))
	pagePattern := regexp.MustCompile(`(?i)^` + base + `_(\d+)_`)
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return err
	}
	outputs := []extractedPDFVisual{}
	totalBytes := int64(0)
	pageCounts := map[int]int{}
	neededPageSet := map[int]struct{}{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := pagePattern.FindStringSubmatch(entry.Name())
		if len(match) != 2 {
			continue
		}
		page, parseErr := strconv.Atoi(match[1])
		if parseErr != nil || page < 1 || page > info.PageCount {
			return fmt.Errorf("PDF image extraction returned an invalid page identity: %s", entry.Name())
		}
		path := filepath.Join(outDir, entry.Name())
		fileInfo, statErr := entry.Info()
		if statErr != nil || !fileInfo.Mode().IsRegular() {
			return fmt.Errorf("PDF image extraction returned an invalid file: %s", entry.Name())
		}
		totalBytes += fileInfo.Size()
		if len(outputs)+1 > maximumImages || totalBytes > maximumBytes {
			return errors.New("PDF embedded images exceed the configured extraction limits; split the source or raise the explicit batch limits")
		}
		file, openErr := os.Open(path)
		if openErr != nil {
			return openErr
		}
		config, _, decodeErr := image.DecodeConfig(file)
		_ = file.Close()
		if decodeErr != nil {
			return fmt.Errorf("PDF embedded image is not a supported raster: %s", entry.Name())
		}
		pageCounts[page]++
		neededPageSet[page] = struct{}{}
		outputs = append(outputs, extractedPDFVisual{
			Path: path, Page: page, ImageIndex: pageCounts[page], PixelWidth: config.Width, PixelHeight: config.Height,
			SourceLocator: fmt.Sprintf("pdf:page:%d:image:%d", page, pageCounts[page]),
		})
	}
	neededPages := make([]int, 0, len(neededPageSet))
	for page := range neededPageSet {
		neededPages = append(neededPages, page)
	}
	sort.Ints(neededPages)
	pageTexts := map[int]string{}
	pageTextAvailable := len(neededPages) == 0
	if len(neededPages) > 0 {
		browser := findBrowser(opts["browser"])
		if browser != "" {
			extracted, _, textErr := extractPDFPageTextsForPages(browser, input, neededPages)
			if textErr == nil {
				pageTexts = extracted
				pageTextAvailable = len(pageTexts) == len(neededPages)
			}
		}
	}
	for i := range outputs {
		if text, ok := pageTexts[outputs[i].Page]; ok {
			context := compactPDFVisualText(text, 1200)
			outputs[i].NearbyText = context
			outputs[i].Caption = pdfVisualCaption(context)
		}
	}
	sort.Slice(outputs, func(i, j int) bool {
		if outputs[i].Page != outputs[j].Page {
			return outputs[i].Page < outputs[j].Page
		}
		return outputs[i].ImageIndex < outputs[j].ImageIndex
	})
	writeJSON(os.Stdout, result{
		"ok": true, "operation": "visual-extract", "input": input, "pageCount": info.PageCount,
		"outputs": outputs, "imageCount": len(outputs), "totalBytes": totalBytes,
		"pageTextAvailable": pageTextAvailable,
	})
	return nil
}

func compactPDFVisualText(value string, limit int) string {
	compact := strings.Join(strings.Fields(value), " ")
	if len([]rune(compact)) <= limit {
		return compact
	}
	return string([]rune(compact)[:limit])
}

func pdfVisualCaption(context string) string {
	match := pdfCaptionPattern.FindStringSubmatch(context)
	if len(match) != 2 {
		return ""
	}
	return compactPDFVisualText(match[1], 300)
}
