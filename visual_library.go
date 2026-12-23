package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type officeVisualLibraryCatalog struct {
	SchemaVersion int                        `json:"schemaVersion"`
	CatalogID     string                     `json:"catalogId"`
	Revision      int                        `json:"revision"`
	UpdatedAt     string                     `json:"updatedAt"`
	Assets        []officeVisualLibraryAsset `json:"assets"`
}

type officeVisualLibraryAsset struct {
	AssetID               string                       `json:"assetId"`
	SHA256                string                       `json:"sha256"`
	NormalizedSHA256      string                       `json:"normalizedSha256,omitempty"`
	OriginalBlob          string                       `json:"originalBlob"`
	NormalizedBlob        string                       `json:"normalizedBlob,omitempty"`
	MediaKind             string                       `json:"mediaKind"`
	Role                  string                       `json:"role"`
	AssetClass            string                       `json:"assetClass"`
	Scope                 string                       `json:"scope"`
	Authority             string                       `json:"authority"`
	SourceRef             string                       `json:"sourceRef"`
	SourceTitle           string                       `json:"sourceTitle"`
	SourceSHA256          string                       `json:"sourceSha256"`
	SourceLocator         string                       `json:"sourceLocator"`
	Occurrences           []officeAssetOccurrence      `json:"occurrences,omitempty"`
	PixelWidth            *int                         `json:"pixelWidth,omitempty"`
	PixelHeight           *int                         `json:"pixelHeight,omitempty"`
	NormalizedPixelWidth  *int                         `json:"normalizedPixelWidth,omitempty"`
	NormalizedPixelHeight *int                         `json:"normalizedPixelHeight,omitempty"`
	Orientation           string                       `json:"orientation"`
	Background            string                       `json:"background,omitempty"`
	Subject               string                       `json:"subject,omitempty"`
	FocalPoint            *officeNormalizedPoint       `json:"focalPoint,omitempty"`
	TextSafeRegions       []officeNormalizedRect       `json:"textSafeRegions,omitempty"`
	Operations            []string                     `json:"operations,omitempty"`
	Variants              []officeVisualLibraryVariant `json:"variants,omitempty"`
	Quality               *officeVisualAssetQuality    `json:"quality,omitempty"`
	PreferredOnLight      string                       `json:"preferredOnLight,omitempty"`
	PreferredOnDark       string                       `json:"preferredOnDark,omitempty"`
	ApprovedAt            string                       `json:"approvedAt"`
}

type officeVisualLibraryVariant struct {
	VariantID   string   `json:"variantId"`
	Blob        string   `json:"blob"`
	SHA256      string   `json:"sha256"`
	Purpose     string   `json:"purpose"`
	AspectRatio string   `json:"aspectRatio,omitempty"`
	Background  string   `json:"background,omitempty"`
	PixelWidth  int      `json:"pixelWidth"`
	PixelHeight int      `json:"pixelHeight"`
	Operations  []string `json:"operations"`
}

func visualLibraryPromoteCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["asset"] == "" || strings.TrimSpace(opts["scope"]) == "" || opts["confirmed-by-user"] != "true" {
		return errors.New(commandUsage("visual-library-promote"))
	}
	project, projectPath, err := readOfficeProject(positional[0])
	if err != nil {
		return err
	}
	projectDir := filepath.Dir(projectPath)
	if _, err := verifyProjectVisualAssets(project, projectDir); err != nil {
		return err
	}
	selected, err := parseVisualAssetSelection(opts["asset"])
	if err != nil {
		return err
	}
	root, err := resolveVisualLibraryRoot(opts["library-dir"])
	if err != nil {
		return err
	}
	release, err := acquireVisualLibraryLock(root)
	if err != nil {
		return err
	}
	defer release()
	catalog, err := readVisualLibraryCatalog(root)
	if err != nil {
		return err
	}
	assets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		assets[asset.AssetID] = asset
	}
	sources := map[string]officeProjectSource{}
	for _, source := range project.Sources {
		sources[source.SourceID] = source
	}
	entries := map[string]officeVisualLibraryAsset{}
	for _, entry := range catalog.Assets {
		entries[entry.AssetID] = entry
	}
	promoted := []string{}
	for _, assetID := range selected {
		asset, found := assets[assetID]
		if !found {
			return fmt.Errorf("visual asset is unavailable in the project: %s", assetID)
		}
		source := sources[asset.SourceRef]
		originalExt := strings.ToLower(filepath.Ext(asset.Path))
		if originalExt == "" || len(originalExt) > 10 {
			originalExt = ".bin"
		}
		originalBlob := filepath.ToSlash(filepath.Join("blobs", asset.SHA256[:2], asset.SHA256+originalExt))
		if err := materializeVisualLibraryBlob(root, originalBlob, resolveProjectPath(projectDir, asset.Path), asset.SHA256); err != nil {
			return err
		}
		normalizedBlob := ""
		if asset.NormalizedPath != "" {
			normalizedBlob = filepath.ToSlash(filepath.Join("blobs", asset.NormalizedSHA256[:2], asset.NormalizedSHA256+".png"))
			if err := materializeVisualLibraryBlob(root, normalizedBlob, resolveProjectPath(projectDir, asset.NormalizedPath), asset.NormalizedSHA256); err != nil {
				return err
			}
		}
		libraryVariants := make([]officeVisualLibraryVariant, 0, len(asset.Variants))
		for _, variant := range asset.Variants {
			blob := filepath.ToSlash(filepath.Join("blobs", variant.SHA256[:2], variant.SHA256+".png"))
			if err := materializeVisualLibraryBlob(root, blob, resolveProjectPath(projectDir, variant.Path), variant.SHA256); err != nil {
				return err
			}
			libraryVariants = append(libraryVariants, officeVisualLibraryVariant{
				VariantID: variant.VariantID, Blob: blob, SHA256: variant.SHA256, Purpose: variant.Purpose,
				AspectRatio: variant.AspectRatio, Background: variant.Background,
				PixelWidth: variant.PixelWidth, PixelHeight: variant.PixelHeight, Operations: variant.Operations,
			})
		}
		authority := strings.TrimSpace(opts["authority"])
		if authority == "" {
			authority = "user_confirmed"
		}
		entry := officeVisualLibraryAsset{
			AssetID: asset.AssetID, SHA256: asset.SHA256, NormalizedSHA256: asset.NormalizedSHA256,
			OriginalBlob: originalBlob, NormalizedBlob: normalizedBlob, MediaKind: asset.MediaKind,
			Role: asset.Role, AssetClass: asset.AssetClass, Scope: strings.TrimSpace(opts["scope"]), Authority: authority,
			SourceRef: asset.SourceRef, SourceTitle: source.Title, SourceSHA256: source.SHA256,
			SourceLocator: asset.SourceLocator, Occurrences: asset.Occurrences,
			PixelWidth: asset.PixelWidth, PixelHeight: asset.PixelHeight,
			NormalizedPixelWidth: asset.NormalizedPixelWidth, NormalizedPixelHeight: asset.NormalizedPixelHeight,
			Orientation: asset.Orientation,
			Background:  asset.Background, Subject: asset.Subject, FocalPoint: asset.FocalPoint,
			TextSafeRegions: asset.TextSafeRegions, Operations: asset.Operations,
			Variants: libraryVariants, Quality: asset.Quality,
			PreferredOnLight: asset.PreferredOnLight, PreferredOnDark: asset.PreferredOnDark,
			ApprovedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if existing, found := entries[asset.AssetID]; found && (existing.SHA256 != entry.SHA256 || existing.NormalizedSHA256 != entry.NormalizedSHA256) {
			return fmt.Errorf("visual library identity collision for %s", asset.AssetID)
		}
		entries[asset.AssetID] = entry
		promoted = append(promoted, asset.AssetID)
	}
	catalog.Assets = catalog.Assets[:0]
	for _, entry := range entries {
		catalog.Assets = append(catalog.Assets, entry)
	}
	sort.Slice(catalog.Assets, func(i, j int) bool { return catalog.Assets[i].AssetID < catalog.Assets[j].AssetID })
	catalog.Revision++
	catalog.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := writeVisualLibraryCatalog(root, catalog); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "visual-library-promote", "libraryDirectory": root, "catalogRevision": catalog.Revision, "promoted": promoted, "assetCount": len(catalog.Assets), "localOnly": true})
	return nil
}

func visualLibraryListCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 0 {
		return errors.New(commandUsage("visual-library-list"))
	}
	root, err := resolveVisualLibraryRoot(opts["library-dir"])
	if err != nil {
		return err
	}
	catalog, err := readVisualLibraryCatalog(root)
	if err != nil {
		return err
	}
	assets := []officeVisualLibraryAsset{}
	for _, asset := range catalog.Assets {
		if opts["role"] == "" || asset.Role == opts["role"] {
			assets = append(assets, asset)
		}
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "visual-library-list", "libraryDirectory": root, "catalogRevision": catalog.Revision, "assets": assets, "count": len(assets), "localOnly": true})
	return nil
}

func visualLibraryAttachCommand(args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 || opts["asset"] == "" || opts["out"] == "" {
		return errors.New(commandUsage("visual-library-attach"))
	}
	project, projectPath, err := readOfficeProject(positional[0])
	if err != nil {
		return err
	}
	if project.Goal.ProjectPhase != "intake" && project.ContentVisualPlan == nil {
		return errors.New("attach enterprise visuals during intake, before semantic planning, or to a delivery project that already binds the selected assets")
	}
	outputPath, err := filepath.Abs(opts["out"])
	if err != nil {
		return err
	}
	projectDir := filepath.Dir(projectPath)
	if !sameDirectory(projectDir, filepath.Dir(outputPath)) {
		return errors.New("visual-library-attach output must stay beside the OfficeProject so existing relative source and template paths remain valid")
	}
	if _, err := os.Stat(outputPath); err == nil && opts["force"] != "true" {
		return fmt.Errorf("output project already exists: %s", outputPath)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	selected, err := parseVisualAssetSelection(opts["asset"])
	if err != nil {
		return err
	}
	root, err := resolveVisualLibraryRoot(opts["library-dir"])
	if err != nil {
		return err
	}
	catalog, err := readVisualLibraryCatalog(root)
	if err != nil {
		return err
	}
	entries := map[string]officeVisualLibraryAsset{}
	for _, entry := range catalog.Assets {
		entries[entry.AssetID] = entry
	}
	projectAssets := map[string]officeVisualAsset{}
	for _, asset := range project.VisualAssets {
		projectAssets[asset.AssetID] = asset
	}
	sourceIDs := map[string]bool{}
	for _, source := range project.Sources {
		sourceIDs[source.SourceID] = true
	}
	attached := []string{}
	for _, assetID := range selected {
		entry, found := entries[assetID]
		if !found {
			return fmt.Errorf("approved visual asset is unavailable in the local library: %s", assetID)
		}
		sourceID := "visual-source-" + entry.SHA256[:16]
		originalExt := filepath.Ext(entry.OriginalBlob)
		assetDir := filepath.Join(projectDir, "visual-assets", "library", entry.AssetID)
		originalTarget := filepath.Join(assetDir, "original"+originalExt)
		if err := copyVerifiedVisualLibraryBlob(root, entry.OriginalBlob, originalTarget, entry.SHA256); err != nil {
			return err
		}
		normalizedTarget := ""
		normalizedRelative := ""
		if entry.NormalizedBlob != "" {
			normalizedTarget = filepath.Join(assetDir, "normalized.png")
			if err := copyVerifiedVisualLibraryBlob(root, entry.NormalizedBlob, normalizedTarget, entry.NormalizedSHA256); err != nil {
				return err
			}
			normalizedRelative = relativeProjectPath(projectDir, normalizedTarget)
		}
		projectVariants := make([]officeVisualAssetVariant, 0, len(entry.Variants))
		for _, variant := range entry.Variants {
			variantTarget := filepath.Join(assetDir, "variants", variant.VariantID+".png")
			if err := copyVerifiedVisualLibraryBlob(root, variant.Blob, variantTarget, variant.SHA256); err != nil {
				return err
			}
			projectVariants = append(projectVariants, officeVisualAssetVariant{
				VariantID: variant.VariantID, Path: relativeProjectPath(projectDir, variantTarget),
				SHA256: variant.SHA256, Purpose: variant.Purpose, AspectRatio: variant.AspectRatio,
				Background: variant.Background, PixelWidth: variant.PixelWidth, PixelHeight: variant.PixelHeight,
				Operations: variant.Operations,
			})
		}
		if existing, found := projectAssets[entry.AssetID]; found {
			if existing.SHA256 != entry.SHA256 {
				return fmt.Errorf("OfficeProject already contains a conflicting visual asset: %s", entry.AssetID)
			}
			continue
		}
		if !sourceIDs[sourceID] {
			project.Sources = append(project.Sources, officeProjectSource{
				SourceID: sourceID, Path: relativeProjectPath(projectDir, originalTarget), SHA256: entry.SHA256,
				Format: strings.TrimPrefix(strings.ToLower(originalExt), "."), Title: entry.SourceTitle,
				Origin: "local_enterprise_visual_library", SourceKind: "enterprise_visual_asset", Role: "brand_reference",
			})
			sourceIDs[sourceID] = true
			if project.MaterialBundle != nil {
				project.MaterialBundle.Items = append(project.MaterialBundle.Items, officeMaterialBundleItem{
					MaterialID: "material-" + entry.SHA256[:16], SourceRef: sourceID, Kind: "image", Role: "brand_reference",
					ExtractedKinds: []string{"image", "metadata"}, Confidence: 1,
				})
			}
		}
		attachedLocator := "visual-library:" + entry.AssetID
		attachedOccurrences := []officeAssetOccurrence{{SourceRef: sourceID, SourceLocator: attachedLocator}}
		for _, occurrence := range entry.Occurrences {
			originLocator := "visual-library-origin:" + occurrence.SourceLocator
			if len(originLocator) > 500 {
				originLocator = originLocator[:500]
			}
			attachedOccurrences = append(attachedOccurrences, officeAssetOccurrence{
				SourceRef: sourceID, SourceLocator: originLocator, Page: occurrence.Page,
				Caption: occurrence.Caption, NearbyText: occurrence.NearbyText, Element: occurrence.Element,
			})
		}
		project.VisualAssets = append(project.VisualAssets, officeVisualAsset{
			AssetID: entry.AssetID, SourceRef: sourceID, Path: relativeProjectPath(projectDir, originalTarget), SHA256: entry.SHA256,
			NormalizedPath: normalizedRelative, NormalizedSHA256: entry.NormalizedSHA256,
			MediaKind: entry.MediaKind, Role: entry.Role, AssetClass: entry.AssetClass, ApprovalStatus: "approved",
			SourceLocator: attachedLocator, Occurrences: attachedOccurrences,
			PixelWidth: entry.PixelWidth, PixelHeight: entry.PixelHeight,
			NormalizedPixelWidth: entry.NormalizedPixelWidth, NormalizedPixelHeight: entry.NormalizedPixelHeight,
			Orientation: entry.Orientation,
			Background:  entry.Background, Subject: entry.Subject, FocalPoint: entry.FocalPoint,
			TextSafeRegions: entry.TextSafeRegions, Operations: entry.Operations,
			Variants: projectVariants, Quality: entry.Quality,
			PreferredOnLight: entry.PreferredOnLight, PreferredOnDark: entry.PreferredOnDark,
		})
		attached = append(attached, entry.AssetID)
	}
	one := 1
	project.Goal.VisualAssetEngineVersion = &one
	if err := validateOfficeProject(project); err != nil {
		return fmt.Errorf("attached OfficeProject is invalid: %w", err)
	}
	if err := writeJSONFileAtomic(outputPath, project); err != nil {
		return err
	}
	writeJSON(os.Stdout, result{"ok": true, "operation": "visual-library-attach", "output": outputPath, "attached": attached, "assetCount": len(project.VisualAssets), "localOnly": true})
	return nil
}

func parseVisualAssetSelection(raw string) ([]string, error) {
	selected := []string{}
	seen := map[string]bool{}
	for _, item := range strings.Split(raw, ",") {
		assetID := strings.TrimSpace(item)
		if !officeProjectIDPattern.MatchString(assetID) || seen[assetID] {
			return nil, fmt.Errorf("invalid or duplicate visual asset selection: %s", assetID)
		}
		seen[assetID] = true
		selected = append(selected, assetID)
	}
	if len(selected) == 0 {
		return nil, errors.New("at least one visual asset is required")
	}
	return selected, nil
}

func resolveVisualLibraryRoot(configured string) (string, error) {
	root := strings.TrimSpace(configured)
	if root == "" {
		root = strings.TrimSpace(os.Getenv("OFFICE_ASSISTANT_DATA_DIR"))
		if root != "" {
			root = filepath.Join(root, "visual-library", "v1")
		}
	}
	if root == "" {
		config, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(config, "OfficeAssistant", "visual-library", "v1")
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return "", err
	}
	return absolute, nil
}

func acquireVisualLibraryLock(root string) (func(), error) {
	path := filepath.Join(root, ".write.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, errors.New("the local enterprise visual library is already being updated; retry after that operation finishes")
		}
		return nil, err
	}
	_, _ = fmt.Fprintf(file, "%d\n", os.Getpid())
	_ = file.Close()
	return func() { _ = os.Remove(path) }, nil
}

func readVisualLibraryCatalog(root string) (officeVisualLibraryCatalog, error) {
	path := filepath.Join(root, "catalog.json")
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return officeVisualLibraryCatalog{SchemaVersion: 1, CatalogID: "office-assistant-enterprise-visuals", Revision: 0, Assets: []officeVisualLibraryAsset{}}, nil
	}
	if err != nil {
		return officeVisualLibraryCatalog{}, err
	}
	var catalog officeVisualLibraryCatalog
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil {
		return officeVisualLibraryCatalog{}, fmt.Errorf("invalid visual library catalog: %w", err)
	}
	if catalog.SchemaVersion != 1 || catalog.CatalogID != "office-assistant-enterprise-visuals" || catalog.Revision < 0 {
		return officeVisualLibraryCatalog{}, errors.New("visual library catalog identity is invalid")
	}
	seen := map[string]bool{}
	for _, asset := range catalog.Assets {
		if !officeProjectIDPattern.MatchString(asset.AssetID) || !sha256Pattern.MatchString(asset.SHA256) || seen[asset.AssetID] || strings.TrimSpace(asset.OriginalBlob) == "" || strings.TrimSpace(asset.Scope) == "" || strings.TrimSpace(asset.Authority) == "" {
			return officeVisualLibraryCatalog{}, errors.New("visual library catalog contains an invalid or duplicate asset")
		}
		if asset.NormalizedBlob != "" && !sha256Pattern.MatchString(asset.NormalizedSHA256) {
			return officeVisualLibraryCatalog{}, errors.New("visual library normalized asset identity is invalid")
		}
		variantIDs := map[string]bool{}
		for _, variant := range asset.Variants {
			if !officeProjectIDPattern.MatchString(variant.VariantID) || variantIDs[variant.VariantID] ||
				!sha256Pattern.MatchString(variant.SHA256) || strings.TrimSpace(variant.Blob) == "" ||
				variant.PixelWidth <= 0 || variant.PixelHeight <= 0 {
				return officeVisualLibraryCatalog{}, errors.New("visual library variant identity is invalid")
			}
			variantIDs[variant.VariantID] = true
		}
		seen[asset.AssetID] = true
	}
	return catalog, nil
}

func writeVisualLibraryCatalog(root string, catalog officeVisualLibraryCatalog) error {
	return writeJSONFileAtomic(filepath.Join(root, "catalog.json"), catalog)
}

func writeJSONFileAtomic(path string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".json-write-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(body); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return nil
}

func materializeVisualLibraryBlob(root, relative, source, expectedHash string) error {
	target, err := safeVisualLibraryPath(root, relative)
	if err != nil {
		return err
	}
	if hash, err := fileSHA256(target); err == nil {
		if hash != expectedHash {
			return fmt.Errorf("existing visual library blob has an invalid hash: %s", relative)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	if err := copyFile(source, target); err != nil {
		return err
	}
	hash, err := fileSHA256(target)
	if err != nil || hash != expectedHash {
		_ = os.Remove(target)
		return fmt.Errorf("visual library blob failed integrity verification: %s", relative)
	}
	return nil
}

func copyVerifiedVisualLibraryBlob(root, relative, target, expectedHash string) error {
	source, err := safeVisualLibraryPath(root, relative)
	if err != nil {
		return err
	}
	if hash, err := fileSHA256(source); err != nil || hash != expectedHash {
		return fmt.Errorf("approved visual library blob failed integrity verification: %s", relative)
	}
	if existingHash, err := fileSHA256(target); err == nil {
		if existingHash != expectedHash {
			return fmt.Errorf("project visual asset path already contains different content: %s", target)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := copyFile(source, target); err != nil {
		return err
	}
	hash, err := fileSHA256(target)
	if err != nil || hash != expectedHash {
		return fmt.Errorf("attached visual library blob failed integrity verification: %s", target)
	}
	return nil
}

func safeVisualLibraryPath(root, relative string) (string, error) {
	if filepath.IsAbs(relative) {
		return "", errors.New("visual library catalog must use relative blob paths")
	}
	target := filepath.Join(root, filepath.FromSlash(relative))
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("visual library blob path escapes the configured library")
	}
	return target, nil
}

func sameDirectory(left, right string) bool {
	a, errA := filepath.Abs(left)
	b, errB := filepath.Abs(right)
	return errA == nil && errB == nil && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func relativeProjectPath(root, path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(relative)
}
