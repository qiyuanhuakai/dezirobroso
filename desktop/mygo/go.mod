module dezirobroso/desktop/mygo

go 1.27.3

require (
	dezirobroso v0.0.0
	github.com/egoist/mygo v1.0.0-beta.11
	github.com/qiyuanhuakai/deziro-ui/packages/ui-native v0.6.3
	github.com/qiyuanhuakai/deziro-ui/packages/ui-presets v0.6.3
	golang.org/x/image v0.46.0
)

require (
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/tdewolff/parse/v2 v2.25.0 // indirect
	golang.org/x/net v0.59.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace dezirobroso => ../..

// Keep the shared image helpers at the core's pinned version.
replace golang.org/x/image => golang.org/x/image v0.30.0
