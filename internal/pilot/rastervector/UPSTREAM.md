# Rasterizer provenance

This internal package uses the rasterizer from `golang.org/x/image/vector` v0.30.0. The scan conversion and fixed-point, floating-point and AMD64 assembly accumulation files retain the upstream implementation. The local `Coverage16` method exposes the accumulated mask so the compositor can consume it directly. The import-path comment and generator directives were removed from the copied package. The generating sources remain in the upstream module.

When upgrading, keep `coverage.go` and re-run the coverage comparison against the pinned upstream module, along with the drawing and export replay checks.
