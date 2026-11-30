//go:build !webui

package webui

import (
	"io/fs"
	"testing/fstest"
)

const placeholderPage = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Flowalyzer</title></head>
<body style="font-family: system-ui, sans-serif; max-width: 40rem; margin: 4rem auto; line-height: 1.5">
<h1>Flowalyzer</h1>
<p>This binary was built without the web UI.</p>
<p>For development, run <code>mise run web:dev</code> and open the Vite dev server.
To embed the UI, build with <code>mise run build</code>.</p>
</body>
</html>
`

func assets() fs.FS {
	return fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte(placeholderPage)},
	}
}
