# Build-generated embedded resources

`scripts/build-officepdf-runtime.mjs` verifies and materializes the pinned PDF.js files, Unicode font, license notices, and a platform-matched pdfcpu executable in this directory before compiling each release target.

The generated binaries and third-party assets are intentionally excluded from Git. This tracked file keeps the embed directory present so a clean source checkout can compile and run unit tests; a distributable Runtime must always be produced through the build script.
