package main

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpuform "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/form"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/primitives"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

type csvFormExpectedValue struct {
	Kind   string
	Name   string
	Scalar string
	Bool   bool
	Values []string
}

type csvFormRecord struct {
	FileName string
	Values   map[string]csvFormExpectedValue
}

type csvFormConversion struct {
	Payload []byte
	Records []csvFormRecord
}

type formFieldReference struct {
	Kind      string
	Canonical string
	Field     map[string]any
}

func stableFormFieldID(kind string, field map[string]any) (string, error) {
	name, _ := field["name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("exported PDF form contains an unnamed %s field", kind)
	}
	// pdfcpu may reclassify a scalar AcroForm field from textfield to
	// datefield after an ISO date is filled. Field kind is therefore not a
	// stable identity component. Name + location remains stable across that
	// round trip and keeps CSV/JSON submissions addressable.
	identity := map[string]any{"name": name}
	for _, key := range []string{"altname", "page", "pages"} {
		if value, found := field[key]; found {
			identity[key] = value
		}
	}
	encoded, err := json.Marshal(identity)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return fmt.Sprintf("field_%x", digest[:12]), nil
}

func annotateStableFormIdentities(document map[string]any) error {
	rawForms, ok := document["forms"].([]any)
	if !ok {
		return nil
	}
	for _, rawForm := range rawForms {
		form, ok := rawForm.(map[string]any)
		if !ok {
			return errors.New("exported PDF form contains an invalid form template")
		}
		seen := map[string]bool{}
		for _, kind := range supportedFormFieldKinds {
			fields, _ := form[kind].([]any)
			for _, rawField := range fields {
				field, ok := rawField.(map[string]any)
				if !ok {
					return fmt.Errorf("exported PDF form contains an invalid %s field", kind)
				}
				stableID, err := stableFormFieldID(kind, field)
				if err != nil {
					return err
				}
				if seen[stableID] {
					return fmt.Errorf("PDF form contains duplicate stable field identity %q", stableID)
				}
				seen[stableID] = true
				field["stableId"] = stableID
			}
		}
	}
	return nil
}

var supportedFormFieldKinds = []string{
	"textfield", "datefield", "checkbox", "radiobuttongroup", "combobox", "listbox",
}

func cloneFormMap(source map[string]any) (map[string]any, error) {
	body, err := json.Marshal(source)
	if err != nil {
		return nil, err
	}
	var cloned map[string]any
	if err := json.Unmarshal(body, &cloned); err != nil {
		return nil, err
	}
	return cloned, nil
}

func indexFormFields(form map[string]any) (map[string]formFieldReference, error) {
	index := map[string]formFieldReference{}
	for _, kind := range supportedFormFieldKinds {
		rawFields, found := form[kind]
		if !found {
			continue
		}
		fields, ok := rawFields.([]any)
		if !ok {
			return nil, fmt.Errorf("exported PDF form contains invalid %s metadata", kind)
		}
		for _, rawField := range fields {
			field, ok := rawField.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("exported PDF form contains an invalid %s field", kind)
			}
			id, _ := field["id"].(string)
			name, _ := field["name"].(string)
			stableID, _ := field["stableId"].(string)
			if stableID == "" {
				derived, err := stableFormFieldID(kind, field)
				if err != nil {
					return nil, err
				}
				stableID = derived
				field["stableId"] = stableID
			}
			reference := formFieldReference{Kind: kind, Canonical: stableID, Field: field}
			for _, key := range []string{stableID, id, name} {
				if key == "" {
					continue
				}
				if existing, duplicate := index[key]; duplicate && existing.Canonical != reference.Canonical {
					return nil, fmt.Errorf("PDF form field identifier %q is ambiguous", key)
				}
				index[key] = reference
			}
		}
	}
	return index, nil
}

func normalizeSubmittedFormData(currentTemplate, submitted []byte) ([]byte, error) {
	var current map[string]any
	if err := json.Unmarshal(currentTemplate, &current); err != nil {
		return nil, fmt.Errorf("current PDF form JSON was invalid: %w", err)
	}
	if err := annotateStableFormIdentities(current); err != nil {
		return nil, err
	}
	currentForms, ok := current["forms"].([]any)
	if !ok || len(currentForms) != 1 {
		return nil, errors.New("current PDF must contain exactly one form template")
	}
	currentForm, ok := currentForms[0].(map[string]any)
	if !ok {
		return nil, errors.New("current PDF form template is invalid")
	}
	currentIndex, err := indexFormFields(currentForm)
	if err != nil {
		return nil, err
	}

	var document map[string]any
	if err := json.Unmarshal(submitted, &document); err != nil {
		return nil, fmt.Errorf("submitted PDF form JSON was invalid: %w", err)
	}
	rawForms, ok := document["forms"].([]any)
	if !ok {
		return nil, errors.New("submitted PDF form JSON does not contain forms")
	}
	for _, rawForm := range rawForms {
		form, ok := rawForm.(map[string]any)
		if !ok {
			return nil, errors.New("submitted PDF form template is invalid")
		}
		for _, kind := range supportedFormFieldKinds {
			fields, _ := form[kind].([]any)
			for _, rawField := range fields {
				field, ok := rawField.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("submitted PDF form contains an invalid %s field", kind)
				}
				stableID, _ := field["stableId"].(string)
				if stableID == "" {
					stableID, err = stableFormFieldID(kind, field)
					if err != nil {
						return nil, err
					}
				}
				currentField, found := currentIndex[stableID]
				if !found {
					for _, key := range []string{stringValue(field["id"]), stringValue(field["name"])} {
						if key == "" {
							continue
						}
						if candidate, exists := currentIndex[key]; exists {
							currentField, found = candidate, true
							break
						}
					}
				}
				if !found {
					return nil, fmt.Errorf("submitted PDF form field %q does not exist in the current input", stableID)
				}
				field["stableId"] = currentField.Canonical
				for _, key := range []string{"id", "name"} {
					if value, found := currentField.Field[key]; found {
						field[key] = value
					}
				}
			}
		}
	}
	return json.Marshal(document)
}

func parseCSVCheckbox(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "t", "true", "y", "yes", "on":
		return true, nil
	case "0", "f", "false", "n", "no", "off", "":
		return false, nil
	default:
		return false, fmt.Errorf("checkbox value %q must be true/false, yes/no, on/off, or 1/0", value)
	}
}

func parseCSVListBox(value string, multi bool) ([]string, error) {
	if !multi {
		return []string{value}, nil
	}
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "[") {
		var values []string
		if err := json.Unmarshal([]byte(trimmed), &values); err != nil {
			return nil, fmt.Errorf("multi-select list value must be a JSON string array: %w", err)
		}
		return values, nil
	}
	// A comma is ordinary CSV field content. Multi-select values therefore use
	// an explicit JSON array instead of silently treating punctuation as a list.
	return []string{value}, nil
}

func normalizeCSVDateField(value string, field map[string]any) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", nil
	}
	external, _ := field["format"].(string)
	external = strings.ToLower(strings.TrimSpace(external))
	layouts := map[string]string{
		"yyyy-m-d": "2006-1-2", "yyyy-d-m": "2006-2-1", "yyyy-mm-dd": "2006-01-02", "yyyy-dd-mm": "2006-02-01",
		"dd-mm-yyyy": "02-01-2006", "mm-dd-yyyy": "01-02-2006", "d-m-yyyy": "2-1-2006", "m-d-yyyy": "1-2-2006",
		"yyyy/m/d": "2006/1/2", "yyyy/d/m": "2006/2/1", "yyyy/mm/dd": "2006/01/02", "yyyy/dd/mm": "2006/02/01",
		"dd/mm/yyyy": "02/01/2006", "mm/dd/yyyy": "01/02/2006", "d/m/yyyy": "2/1/2006", "m/d/yyyy": "1/2/2006",
		"yyyy.m.d": "2006.1.2", "yyyy.d.m": "2006.2.1", "yyyy.mm.dd": "2006.01.02", "yyyy.dd.mm": "2006.02.01",
		"dd.mm.yyyy": "02.01.2006", "mm.dd.yyyy": "01.02.2006", "d.m.yyyy": "2.1.2006", "m.d.yyyy": "1.2.2006",
	}
	targetLayout, supported := layouts[external]
	if !supported {
		return "", fmt.Errorf("date field format %q is not supported safely", external)
	}
	if _, err := time.Parse(targetLayout, trimmed); err == nil {
		return trimmed, nil
	}
	var parsed time.Time
	var err error
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		parsed, err = time.Parse(layout, trimmed)
		if err == nil {
			return parsed.Format(targetLayout), nil
		}
	}
	return "", fmt.Errorf("date value %q is incompatible with %s or ISO 8601", value, external)
}

func normalizeCSVOutputName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if name == "" {
		return "", nil
	}
	if filepath.Base(name) != name || name == "." || name == ".." {
		return "", errors.New("@filename must be a file name without a directory")
	}
	if !strings.EqualFold(filepath.Ext(name), ".pdf") {
		name += ".pdf"
	}
	return name, nil
}

func convertCSVFormRecords(exported []byte, source io.Reader) (*csvFormConversion, error) {
	var group map[string]any
	if err := json.Unmarshal(exported, &group); err != nil {
		return nil, fmt.Errorf("exported PDF form JSON was invalid: %w", err)
	}
	rawForms, ok := group["forms"].([]any)
	if !ok || len(rawForms) != 1 {
		return nil, errors.New("PDF form export must contain exactly one form template")
	}
	baseForm, ok := rawForms[0].(map[string]any)
	if !ok {
		return nil, errors.New("PDF form export contains an invalid form template")
	}

	reader := csv.NewReader(source)
	reader.FieldsPerRecord = 0
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSV records were invalid: %w", err)
	}
	if len(rows) < 2 {
		return nil, errors.New("CSV records must contain a header and at least one data row")
	}
	headers := rows[0]
	if len(headers) == 0 {
		return nil, errors.New("CSV header is empty")
	}
	headers[0] = strings.TrimPrefix(headers[0], "\ufeff")
	seenHeaders := map[string]bool{}
	for index, header := range headers {
		key := strings.TrimPrefix(strings.TrimSpace(header), "*")
		if key == "" {
			return nil, fmt.Errorf("CSV header %d is empty", index+1)
		}
		if seenHeaders[key] {
			return nil, fmt.Errorf("CSV header %q is duplicated", key)
		}
		seenHeaders[key] = true
	}

	convertedForms := make([]any, 0, len(rows)-1)
	records := make([]csvFormRecord, 0, len(rows)-1)
	for rowIndex, row := range rows[1:] {
		form, err := cloneFormMap(baseForm)
		if err != nil {
			return nil, err
		}
		fieldIndex, err := indexFormFields(form)
		if err != nil {
			return nil, err
		}
		record := csvFormRecord{Values: map[string]csvFormExpectedValue{}}
		for columnIndex, rawHeader := range headers {
			header := strings.TrimSpace(rawHeader)
			lock := strings.HasPrefix(header, "*")
			fieldName := strings.TrimPrefix(header, "*")
			value := row[columnIndex]
			if strings.HasPrefix(value, "*") && !strings.HasPrefix(fieldName, "@") {
				lock = true
				value = strings.TrimPrefix(value, "*")
			}
			switch {
			case fieldName == "@filename":
				name, err := normalizeCSVOutputName(value)
				if err != nil {
					return nil, fmt.Errorf("CSV row %d: %w", rowIndex+2, err)
				}
				if name != "" {
					form["filename"] = name
					record.FileName = name
				}
				continue
			case strings.HasPrefix(fieldName, "@"):
				return nil, fmt.Errorf("CSV header %q is not supported safely; use JSON form data for virtual fields", fieldName)
			}

			reference, found := fieldIndex[fieldName]
			if !found {
				return nil, fmt.Errorf("CSV header %q does not match a PDF form field id or name", fieldName)
			}
			reference.Field["locked"] = lock
			expected := csvFormExpectedValue{Kind: reference.Kind, Name: stringValue(reference.Field["name"])}
			switch reference.Kind {
			case "checkbox":
				parsed, err := parseCSVCheckbox(value)
				if err != nil {
					return nil, fmt.Errorf("CSV row %d field %q: %w", rowIndex+2, fieldName, err)
				}
				reference.Field["value"] = parsed
				expected.Bool = parsed
			case "listbox":
				multi, _ := reference.Field["multi"].(bool)
				values, err := parseCSVListBox(value, multi)
				if err != nil {
					return nil, fmt.Errorf("CSV row %d field %q: %w", rowIndex+2, fieldName, err)
				}
				reference.Field["values"] = values
				expected.Values = values
			case "datefield":
				normalized, err := normalizeCSVDateField(value, reference.Field)
				if err != nil {
					return nil, fmt.Errorf("CSV row %d field %q: %w", rowIndex+2, fieldName, err)
				}
				reference.Field["value"] = normalized
				expected.Scalar = normalized
			default:
				reference.Field["value"] = value
				expected.Scalar = value
			}
			record.Values[reference.Canonical] = expected
		}
		convertedForms = append(convertedForms, form)
		records = append(records, record)
	}
	group["forms"] = convertedForms
	payload, err := json.Marshal(group)
	if err != nil {
		return nil, err
	}
	return &csvFormConversion{Payload: payload, Records: records}, nil
}

func formReadbackValues(exported []byte) (map[string]csvFormExpectedValue, error) {
	var group map[string]any
	if err := json.Unmarshal(exported, &group); err != nil {
		return nil, err
	}
	rawForms, ok := group["forms"].([]any)
	if !ok || len(rawForms) != 1 {
		return nil, errors.New("filled PDF form readback did not contain exactly one form")
	}
	form, ok := rawForms[0].(map[string]any)
	if !ok {
		return nil, errors.New("filled PDF form readback was invalid")
	}
	fields, err := indexFormFields(form)
	if err != nil {
		return nil, err
	}
	values := map[string]csvFormExpectedValue{}
	for _, reference := range fields {
		if _, exists := values[reference.Canonical]; exists {
			continue
		}
		value := csvFormExpectedValue{Kind: reference.Kind, Name: stringValue(reference.Field["name"])}
		switch reference.Kind {
		case "checkbox":
			value.Bool, _ = reference.Field["value"].(bool)
		case "listbox":
			if raw, ok := reference.Field["values"].([]any); ok {
				for _, item := range raw {
					if text, ok := item.(string); ok {
						value.Values = append(value.Values, text)
					}
				}
			}
		default:
			value.Scalar, _ = reference.Field["value"].(string)
		}
		values[reference.Canonical] = value
	}
	return values, nil
}

func verifyCSVFormOutput(output string, expected csvFormRecord, scratch string) error {
	exportedPath := filepath.Join(scratch, filepath.Base(output)+".form.json")
	if _, err := pdfcpuJSON("form", "export", output, exportedPath); err != nil {
		return fmt.Errorf("filled PDF form readback failed: %w", err)
	}
	body, err := os.ReadFile(exportedPath)
	if err != nil {
		return err
	}
	actual, err := formReadbackValues(body)
	if err != nil {
		return err
	}
	for canonical, wanted := range expected.Values {
		got, found := actual[canonical]
		if !found {
			return fmt.Errorf("filled PDF omitted form field %s", canonical)
		}
		matches := wanted.Kind == got.Kind || scalarFormKindsCompatible(wanted.Kind, got.Kind)
		switch wanted.Kind {
		case "checkbox":
			matches = matches && wanted.Bool == got.Bool
		case "listbox":
			matches = matches && strings.Join(wanted.Values, "\x1f") == strings.Join(got.Values, "\x1f")
		default:
			matches = matches && wanted.Scalar == got.Scalar
		}
		if !matches {
			return fmt.Errorf("filled PDF form field %s failed semantic readback", canonical)
		}
	}
	return nil
}

var formDefaultAppearanceFontPattern = regexp.MustCompile(`(?m)(/[^\s]+\s+)([0-9]+(?:\.[0-9]+)?)(\s+Tf)`)
var formAppearanceLiteralPattern = regexp.MustCompile(`(?s)\sTd\s+\((.*?)\)\s+Tj`)
var formAppearanceGeometryPattern = regexp.MustCompile(`(?s)([-0-9.]+)\s+([-0-9.]+)\s+([-0-9.]+)\s+([-0-9.]+)\s+re\s+W\s+n.*?BT\s+/[^\s]+\s+([0-9]+(?:\.[0-9]+)?)\s+Tf.*?([-0-9.]+)\s+([-0-9.]+)\s+Td\s+\((.*?)\)\s+Tj`)

const minimumReadableDateFontSize = 7.0

func formFieldName(field types.Dict, inherited string) (string, error) {
	name, err := field.StringOrHexLiteralEntry("T")
	if err != nil {
		return "", err
	}
	if name != nil && strings.TrimSpace(*name) != "" {
		return strings.TrimSpace(*name), nil
	}
	return inherited, nil
}

func formDefaultAppearance(ctx *model.Context, field types.Dict) (string, error) {
	value, err := field.StringOrHexLiteralEntry("DA")
	if err != nil {
		return "", err
	}
	if value != nil && strings.TrimSpace(*value) != "" {
		return *value, nil
	}
	if ctx.Form != nil {
		value, err = ctx.Form.StringOrHexLiteralEntry("DA")
		if err != nil {
			return "", err
		}
		if value != nil && strings.TrimSpace(*value) != "" {
			return *value, nil
		}
	}
	return "", errors.New("date form field has no default appearance")
}

func fitDateFieldAppearance(ctx *model.Context, field types.Dict, value string) error {
	rectObject, found := field.Find("Rect")
	if !found {
		return errors.New("date form field has no rectangle")
	}
	rectArray, err := ctx.DereferenceArray(rectObject)
	if err != nil {
		return err
	}
	rect, err := ctx.RectForArray(rectArray)
	if err != nil {
		return err
	}
	appearance, err := formDefaultAppearance(ctx, field)
	if err != nil {
		return err
	}
	match := formDefaultAppearanceFontPattern.FindStringSubmatch(appearance)
	if len(match) != 4 {
		return fmt.Errorf("date form field default appearance has no usable font size: %q", appearance)
	}
	currentSize, err := strconv.ParseFloat(match[2], 64)
	if err != nil || currentSize <= 0 {
		return fmt.Errorf("date form field default appearance has an invalid font size: %q", match[2])
	}
	runes := max(1, utf8.RuneCountInString(value))
	// Leave room for borders and for wide digits in common core fonts. Date
	// appearances must remain readable as well as structurally complete: a
	// four-point value technically fits, but is not a usable form result.
	maximumSize := math.Floor((rect.Width() - 6) / (float64(runes) * 0.78))
	if maximumSize < minimumReadableDateFontSize {
		return fmt.Errorf("date form field is too narrow to display %q at a readable size", value)
	}
	targetSize := math.Min(currentSize, maximumSize)
	formattedSize := strconv.FormatFloat(targetSize, 'f', -1, 64)
	appearance = formDefaultAppearanceFontPattern.ReplaceAllString(appearance, "${1}"+formattedSize+"${3}")
	field["DA"] = types.StringLiteral(appearance)
	// Left alignment is deterministic across Acrobat, Chromium and WPS PDF.
	// Right-aligned fields can preserve every glyph in the appearance stream
	// while clipping the leading year at render time.
	field["Q"] = types.Integer(types.AlignLeft)
	// A direct normal appearance is not refreshed by pdfcpu. Rebuilding it
	// makes the visible value, not only the structural /V value, authoritative.
	field.Delete("AP")
	return primitives.EnsureDateFieldAP(ctx, field, value, &appearance, map[string]types.IndirectRef{})
}

func repairDateAppearanceFields(ctx *model.Context, fields types.Array, expectedByName map[string]string, inheritedName string, repaired map[string]bool, depth int) error {
	if depth > 64 {
		return errors.New("PDF form field tree exceeds the supported depth")
	}
	for _, object := range fields {
		field, err := ctx.DereferenceDict(object)
		if err != nil {
			return err
		}
		name, err := formFieldName(field, inheritedName)
		if err != nil {
			return err
		}
		_, hasAppearance := field.Find("AP")
		_, hasKids := field.Find("Kids")
		if value, found := expectedByName[name]; found && (hasAppearance || !hasKids) {
			if err := fitDateFieldAppearance(ctx, field, value); err != nil {
				return fmt.Errorf("date form field %q appearance repair failed: %w", name, err)
			}
			repaired[name] = true
		}
		if kidsObject, found := field.Find("Kids"); found {
			kids, err := ctx.DereferenceArray(kidsObject)
			if err != nil {
				return err
			}
			if err := repairDateAppearanceFields(ctx, kids, expectedByName, name, repaired, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func dateAppearanceContent(ctx *model.Context, field types.Dict) ([]byte, error) {
	appearanceObject, found := field.Find("AP")
	if !found {
		return nil, errors.New("date form field has no appearance dictionary")
	}
	appearance, err := ctx.DereferenceDict(appearanceObject)
	if err != nil {
		return nil, err
	}
	normalObject, found := appearance.Find("N")
	if !found {
		return nil, errors.New("date form field has no normal appearance")
	}
	stream, _, err := ctx.DereferenceStreamDict(normalObject)
	if err != nil {
		return nil, err
	}
	if stream == nil {
		return nil, errors.New("date form field normal appearance is not a stream")
	}
	if err := stream.Decode(); err != nil {
		return nil, err
	}
	return stream.Content, nil
}

func appearanceLiteralGlyphCount(content []byte) int {
	match := formAppearanceLiteralPattern.FindSubmatch(content)
	if len(match) != 2 {
		return 0
	}
	payload := match[1]
	utf16Like := len(payload)%2 == 0 && len(payload) > 0
	if utf16Like {
		for index := 0; index < len(payload); index += 2 {
			if payload[index] != 0 {
				utf16Like = false
				break
			}
		}
	}
	if utf16Like {
		return len(payload) / 2
	}
	return utf8.RuneCount(payload)
}

func verifyDateAppearanceGeometry(content []byte, value string) error {
	match := formAppearanceGeometryPattern.FindSubmatch(content)
	if len(match) != 9 {
		return errors.New("visible appearance has no verifiable clip and text geometry")
	}
	values := make([]float64, 7)
	for index := range values {
		parsed, err := strconv.ParseFloat(string(match[index+1]), 64)
		if err != nil {
			return errors.New("visible appearance contains invalid geometry")
		}
		values[index] = parsed
	}
	clipX, clipY, clipWidth, clipHeight := values[0], values[1], values[2], values[3]
	fontSize, textX, textY := values[4], values[5], values[6]
	if clipWidth <= 0 || clipHeight <= 0 || fontSize < minimumReadableDateFontSize {
		return errors.New("visible appearance is too small to read safely")
	}
	if textX < clipX-0.01 || textY < clipY-0.01 || textY+fontSize > clipY+clipHeight+0.01 {
		return errors.New("visible appearance starts outside the field clip")
	}
	// Numeric dates use core-font digits and separators. 0.78 em per rune is
	// deliberately conservative, matching the fitter above and preventing a
	// complete-but-clipped leading year from passing readback.
	estimatedWidth := float64(utf8.RuneCountInString(value)) * fontSize * 0.78
	if textX+estimatedWidth > clipX+clipWidth+0.01 {
		return errors.New("visible appearance extends beyond the field clip")
	}
	return nil
}

func verifyDateAppearanceFields(ctx *model.Context, fields types.Array, expectedByName map[string]string, inheritedName string, verified map[string]bool, depth int) error {
	if depth > 64 {
		return errors.New("PDF form field tree exceeds the supported depth")
	}
	for _, object := range fields {
		field, err := ctx.DereferenceDict(object)
		if err != nil {
			return err
		}
		name, err := formFieldName(field, inheritedName)
		if err != nil {
			return err
		}
		_, hasAppearance := field.Find("AP")
		_, hasKids := field.Find("Kids")
		if value, found := expectedByName[name]; found && (hasAppearance || !hasKids) {
			content, err := dateAppearanceContent(ctx, field)
			if err != nil {
				return fmt.Errorf("date form field %q appearance readback failed: %w", name, err)
			}
			if glyphCount := appearanceLiteralGlyphCount(content); glyphCount != utf8.RuneCountInString(value) {
				return fmt.Errorf("date form field %q visible appearance contains %d glyphs but the structural value requires %d", name, glyphCount, utf8.RuneCountInString(value))
			}
			if err := verifyDateAppearanceGeometry(content, value); err != nil {
				return fmt.Errorf("date form field %q visible appearance is clipped or unreadable: %w", name, err)
			}
			verified[name] = true
		}
		if kidsObject, found := field.Find("Kids"); found {
			kids, err := ctx.DereferenceArray(kidsObject)
			if err != nil {
				return err
			}
			if err := verifyDateAppearanceFields(ctx, kids, expectedByName, name, verified, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyCSVDateAppearances(output string, expectedByName map[string]string) error {
	ctx, err := api.ReadContextFile(output)
	if err != nil {
		return err
	}
	fields, err := pdfcpuform.Fields(ctx.XRefTable)
	if err != nil {
		return err
	}
	verified := map[string]bool{}
	if err := verifyDateAppearanceFields(ctx, fields, expectedByName, "", verified, 0); err != nil {
		return err
	}
	for name := range expectedByName {
		if !verified[name] {
			return fmt.Errorf("filled PDF omitted visible date form appearance for %q", name)
		}
	}
	return nil
}

func repairCSVDateAppearances(output string, expected csvFormRecord) error {
	expectedByName := map[string]string{}
	for _, value := range expected.Values {
		if value.Kind == "datefield" && value.Name != "" && value.Scalar != "" {
			expectedByName[value.Name] = value.Scalar
		}
	}
	if len(expectedByName) == 0 {
		return nil
	}
	ctx, err := api.ReadContextFile(output)
	if err != nil {
		return err
	}
	fields, err := pdfcpuform.Fields(ctx.XRefTable)
	if err != nil {
		return err
	}
	repaired := map[string]bool{}
	if err := repairDateAppearanceFields(ctx, fields, expectedByName, "", repaired, 0); err != nil {
		return err
	}
	for name := range expectedByName {
		if !repaired[name] {
			return fmt.Errorf("filled PDF omitted date form appearance for %q", name)
		}
	}
	staged := filepath.Join(filepath.Dir(output), fmt.Sprintf(".%s.%d.appearance.pdf", filepath.Base(output), time.Now().UnixNano()))
	defer os.Remove(staged)
	if err := api.WriteContextFile(ctx, staged); err != nil {
		return err
	}
	if err := replaceOutput(staged, output, true); err != nil {
		return err
	}
	if err := verifyCSVDateAppearances(output, expectedByName); err != nil {
		return err
	}
	return nil
}

func stringValue(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

func scalarFormKindsCompatible(left, right string) bool {
	scalar := func(kind string) bool { return kind == "textfield" || kind == "datefield" }
	return scalar(left) && scalar(right)
}

func csvRecordForOutput(records []csvFormRecord, output string, fallbackIndex int, used map[int]bool) (csvFormRecord, int, error) {
	base := filepath.Base(output)
	for index, record := range records {
		if record.FileName != "" && strings.EqualFold(record.FileName, base) {
			if used[index] {
				return csvFormRecord{}, -1, fmt.Errorf("CSV output name %q is duplicated", base)
			}
			return record, index, nil
		}
	}
	if fallbackIndex >= 0 && fallbackIndex < len(records) && records[fallbackIndex].FileName == "" && !used[fallbackIndex] {
		return records[fallbackIndex], fallbackIndex, nil
	}
	for index, record := range records {
		if record.FileName == "" && !used[index] {
			return record, index, nil
		}
	}
	return csvFormRecord{}, -1, fmt.Errorf("filled PDF output %q could not be matched to a CSV record", base)
}

// runFormOperation exposes pdfcpu's AcroForm implementation through the same
// public, self-contained Runtime used for the rest of Office PDF delivery.
// No desktop product or private Host is involved.
func runFormOperation(operation string, args []string) error {
	opts, positional, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		return errors.New(commandUsage(operation))
	}
	input, err := absoluteExistingFile(positional[0])
	if err != nil {
		return err
	}
	if strings.ToLower(filepath.Ext(input)) != ".pdf" {
		return errors.New("form input must be a PDF")
	}

	switch operation {
	case "form-list":
		body, err := pdfcpuJSON("form", "list", "--json", input)
		if err != nil {
			return err
		}
		var form map[string]any
		if err := json.Unmarshal([]byte(body), &form); err != nil {
			return fmt.Errorf("PDF form field JSON was invalid: %w", err)
		}
		if err := annotateStableFormIdentities(form); err != nil {
			return err
		}
		writeJSON(os.Stdout, result{"ok": true, "operation": operation, "input": input, "form": form})
		return nil
	case "form-export":
		if opts["out"] == "" {
			return errors.New(commandUsage(operation))
		}
		out, err := absoluteOutputFile(opts["out"], ".json")
		if err != nil {
			return err
		}
		if err := refuseExisting(out, opts["force"] == "true"); err != nil {
			return err
		}
		staged := filepath.Join(filepath.Dir(out), fmt.Sprintf(".%s.%d.staged.json", filepath.Base(out), time.Now().UnixNano()))
		defer os.Remove(staged)
		if _, err := pdfcpuJSON("form", "export", input, staged); err != nil {
			return err
		}
		if err := waitForStableFile(staged, 10*time.Second); err != nil {
			return err
		}
		body, err := os.ReadFile(staged)
		if err != nil {
			return err
		}
		var document map[string]any
		if err := json.Unmarshal(body, &document); err != nil {
			return fmt.Errorf("PDF form export JSON was invalid: %w", err)
		}
		if err := annotateStableFormIdentities(document); err != nil {
			return err
		}
		body, err = json.MarshalIndent(document, "", "  ")
		if err != nil {
			return err
		}
		body = append(body, '\n')
		if err := os.WriteFile(staged, body, 0o600); err != nil {
			return err
		}
		if err := replaceOutput(staged, out, opts["force"] == "true"); err != nil {
			return err
		}
		writeJSON(os.Stdout, result{"ok": true, "operation": operation, "input": input, "output": out})
		return nil
	case "form-fill":
		if opts["data"] == "" || opts["out"] == "" {
			return errors.New(commandUsage(operation))
		}
		data, err := absoluteExistingFile(opts["data"])
		if err != nil {
			return err
		}
		out, err := absoluteOutputFile(opts["out"], ".pdf")
		if err != nil {
			return err
		}
		force := opts["force"] == "true"
		if err := refuseExisting(out, force); err != nil {
			return err
		}
		scratch, err := os.MkdirTemp(filepath.Dir(out), ".officepdf-form-fill-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		templatePath := filepath.Join(scratch, "current-form.json")
		if _, err := pdfcpuJSON("form", "export", input, templatePath); err != nil {
			return fmt.Errorf("PDF form template export failed: %w", err)
		}
		currentTemplate, err := os.ReadFile(templatePath)
		if err != nil {
			return err
		}
		submitted, err := os.ReadFile(data)
		if err != nil {
			return err
		}
		normalized, err := normalizeSubmittedFormData(currentTemplate, submitted)
		if err != nil {
			return err
		}
		normalizedPath := filepath.Join(scratch, "submitted.safe.json")
		if err := os.WriteFile(normalizedPath, normalized, 0o600); err != nil {
			return err
		}
		staged := filepath.Join(filepath.Dir(out), fmt.Sprintf(".%s.%d.staged.pdf", filepath.Base(out), time.Now().UnixNano()))
		defer os.Remove(staged)
		if _, err := pdfcpuJSON("form", "fill", input, normalizedPath, staged); err != nil {
			return err
		}
		if _, err := pdfcpuJSON("validate", staged); err != nil {
			return fmt.Errorf("filled PDF failed validation: %w", err)
		}
		if err := replaceOutput(staged, out, force); err != nil {
			return err
		}
		writeJSON(os.Stdout, result{"ok": true, "operation": operation, "input": input, "data": data, "output": out})
		return nil
	case "form-multifill":
		if opts["data"] == "" || opts["out-dir"] == "" {
			return errors.New(commandUsage(operation))
		}
		data, err := absoluteExistingFile(opts["data"])
		if err != nil {
			return err
		}
		outDir, err := filepath.Abs(opts["out-dir"])
		if err != nil {
			return err
		}
		mode := strings.TrimSpace(opts["mode"])
		if mode == "" {
			mode = "single"
		}
		if mode != "single" && mode != "merge" {
			return errors.New("--mode must be single or merge")
		}
		if err := os.MkdirAll(filepath.Dir(outDir), 0o755); err != nil {
			return err
		}
		scratch, err := os.MkdirTemp(filepath.Dir(outDir), ".officepdf-form-multifill-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(scratch)
		stage := filepath.Join(scratch, "outputs")
		if err := os.Mkdir(stage, 0o755); err != nil {
			return err
		}
		dataForRuntime := data
		var csvConversion *csvFormConversion
		if strings.EqualFold(filepath.Ext(data), ".csv") {
			templatePath := filepath.Join(scratch, "form-template.json")
			if _, err := pdfcpuJSON("form", "export", input, templatePath); err != nil {
				return fmt.Errorf("PDF form template export failed: %w", err)
			}
			templateBody, err := os.ReadFile(templatePath)
			if err != nil {
				return err
			}
			csvFile, err := os.Open(data)
			if err != nil {
				return err
			}
			csvConversion, err = convertCSVFormRecords(templateBody, csvFile)
			closeErr := csvFile.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
			dataForRuntime = filepath.Join(scratch, "records.safe.json")
			if err := os.WriteFile(dataForRuntime, csvConversion.Payload, 0o600); err != nil {
				return err
			}
		}
		if csvConversion == nil {
			templatePath := filepath.Join(scratch, "current-form.json")
			if _, err := pdfcpuJSON("form", "export", input, templatePath); err != nil {
				return fmt.Errorf("PDF form template export failed: %w", err)
			}
			currentTemplate, err := os.ReadFile(templatePath)
			if err != nil {
				return err
			}
			submitted, err := os.ReadFile(data)
			if err != nil {
				return err
			}
			normalized, err := normalizeSubmittedFormData(currentTemplate, submitted)
			if err != nil {
				return err
			}
			dataForRuntime = filepath.Join(scratch, "records.safe.json")
			if err := os.WriteFile(dataForRuntime, normalized, 0o600); err != nil {
				return err
			}
		}
		runtimeMode := mode
		runtimeStage := stage
		if csvConversion != nil {
			// Always materialize and semantically verify one PDF per CSV record
			// before an optional merge. This prevents a merged file from hiding a
			// truncated or mis-bound field value.
			runtimeMode = "single"
			if mode == "merge" {
				runtimeStage = filepath.Join(stage, "verified-records")
				if err := os.Mkdir(runtimeStage, 0o755); err != nil {
					return err
				}
			}
		}
		call := []string{"form", "multifill", "--mode", runtimeMode, input, dataForRuntime, runtimeStage}
		var explicitOutput string
		if opts["out"] != "" {
			explicitOutput, err = filepath.Abs(opts["out"])
			if err != nil {
				return err
			}
			if csvConversion == nil || mode == "single" {
				call = append(call, filepath.Join(runtimeStage, filepath.Base(explicitOutput)))
			}
		}
		if _, err := pdfcpuJSON(call...); err != nil {
			return err
		}
		stagedOutputs, err := filepath.Glob(filepath.Join(runtimeStage, "*.pdf"))
		if err != nil {
			return err
		}
		sort.Strings(stagedOutputs)
		if len(stagedOutputs) == 0 {
			return errors.New("PDF form batch produced no output files")
		}
		if csvConversion != nil && len(stagedOutputs) != len(csvConversion.Records) {
			return fmt.Errorf("PDF form batch produced %d files for %d CSV records", len(stagedOutputs), len(csvConversion.Records))
		}
		usedCSVRecords := map[int]bool{}
		for index, output := range stagedOutputs {
			var record csvFormRecord
			recordIndex := -1
			if csvConversion != nil {
				record, recordIndex, err = csvRecordForOutput(csvConversion.Records, output, index, usedCSVRecords)
				if err != nil {
					return err
				}
				usedCSVRecords[recordIndex] = true
				if err := repairCSVDateAppearances(output, record); err != nil {
					return fmt.Errorf("CSV record %d: %w", recordIndex+1, err)
				}
			}
			if _, err := pdfcpuJSON("validate", output); err != nil {
				return fmt.Errorf("filled PDF %s failed validation: %w", filepath.Base(output), err)
			}
			if csvConversion != nil {
				if err := verifyCSVFormOutput(output, record, scratch); err != nil {
					return fmt.Errorf("CSV record %d: %w", recordIndex+1, err)
				}
			}
		}
		if csvConversion != nil && mode == "merge" {
			mergedName := strings.TrimSuffix(filepath.Base(input), filepath.Ext(input)) + "_filled.pdf"
			if explicitOutput != "" {
				mergedName = filepath.Base(explicitOutput)
			}
			mergedOutput := filepath.Join(stage, mergedName)
			mergeCall := append([]string{"merge", mergedOutput}, stagedOutputs...)
			if _, err := pdfcpuJSON(mergeCall...); err != nil {
				return fmt.Errorf("verified PDF form records could not be merged: %w", err)
			}
			if _, err := pdfcpuJSON("validate", mergedOutput); err != nil {
				return fmt.Errorf("merged PDF form batch failed validation: %w", err)
			}
			stagedOutputs = []string{mergedOutput}
		}
		force := opts["force"] == "true"
		outputs := make([]string, 0, len(stagedOutputs))
		for _, stagedOutput := range stagedOutputs {
			finalOutput := filepath.Join(outDir, filepath.Base(stagedOutput))
			if explicitOutput != "" && len(stagedOutputs) == 1 {
				finalOutput = explicitOutput
			}
			if err := refuseExisting(finalOutput, force); err != nil {
				return err
			}
			outputs = append(outputs, finalOutput)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return err
		}
		for index, stagedOutput := range stagedOutputs {
			if err := replaceOutput(stagedOutput, outputs[index], force); err != nil {
				return err
			}
		}
		writeJSON(os.Stdout, result{"ok": true, "operation": operation, "input": input, "data": data, "mode": mode, "outputDirectory": outDir, "count": len(outputs), "outputs": outputs, "semanticVerified": csvConversion != nil, "visibleAppearanceVerified": csvConversion != nil})
		return nil
	default:
		return fmt.Errorf("unsupported form operation: %s", operation)
	}
}
