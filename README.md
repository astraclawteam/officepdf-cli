# officepdf

Independent Go CLI runtime for PDF inspection, export, semantic text extraction, visual asset extraction, and Office/PDF delivery verification consumed by AstraCAD `document-service`.

## Build & Test

```bash
# Build Linux x64 binary (populates embed/ PDF.js, Noto Sans SC, and target pdfcpu)
node scripts/build-runtime.mjs --platform linux-x64

# Run Go tests
go test ./...
```
