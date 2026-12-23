package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"regexp"
	"strings"
)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var consistencyWhitespace = regexp.MustCompile(`\s+`)

func consistencyValuesEqual(kind string, left json.RawMessage, right json.RawMessage) (bool, error) {
	if kind == "numeric" || kind == "percentage" || kind == "currency" {
		leftNumber, err := consistencyNumber(kind, left)
		if err != nil {
			return false, err
		}
		rightNumber, err := consistencyNumber(kind, right)
		if err != nil {
			return false, err
		}
		return leftNumber.Cmp(rightNumber) == 0, nil
	}
	if kind != "exact_text" && kind != "date" && kind != "chart_source" && kind != "narrative" {
		return false, fmt.Errorf("unsupported consistency kind: %s", kind)
	}
	leftText, err := consistencyText(left)
	if err != nil {
		return false, err
	}
	rightText, err := consistencyText(right)
	if err != nil {
		return false, err
	}
	// Office and Chromium normalize compatibility punctuation differently
	// (for example，/； may read back as ,/;). Compare both supplied facts and
	// extracted values through the same semantic canonicalization used by the
	// project reader; otherwise a visibly identical claim is reported as a
	// mismatch after its evidence pattern already succeeded.
	return normalizeSemanticText(leftText) == normalizeSemanticText(rightText), nil
}

func consistencyNumber(kind string, raw json.RawMessage) (*big.Rat, error) {
	text, err := consistencyScalar(raw)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, ",", ""))
	if kind == "currency" {
		text = strings.TrimSpace(strings.TrimLeft(text, "¥￥$€£CNYRMBUSD "))
	}
	percentage := strings.HasSuffix(text, "%")
	text = strings.TrimSpace(strings.TrimSuffix(text, "%"))
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil, errors.New("numeric consistency values must be exact decimal scalars")
	}
	if kind == "percentage" && percentage {
		value.Quo(value, big.NewRat(100, 1))
	}
	return value, nil
}

func consistencyText(raw json.RawMessage) (string, error) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", errors.New("text consistency values must be strings")
	}
	return value, nil
}

func consistencyScalar(raw json.RawMessage) (string, error) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", errors.New("consistency value is invalid JSON")
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case json.Number:
		return typed.String(), nil
	default:
		return "", errors.New("numeric consistency values must be strings or numbers")
	}
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read file: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("stat file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("file must be a non-empty regular file")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", fmt.Errorf("hash file: %w", err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
