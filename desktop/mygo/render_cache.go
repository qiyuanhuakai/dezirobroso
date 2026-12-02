package main

import (
	"context"
	"image"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

const (
	maxCachedViewBytes = 128 << 20
	maxCachedViews     = 16
)

type renderKey struct {
	path, projectID, mode string
	revision              workspace.RevisionRef
	scope                 pilot.Scope
}

type renderedView struct {
	image  *image.NRGBA
	digest string
}

type cachedView struct {
	key   renderKey
	value renderedView
}

// The render worker owns the cache. Published views share immutable pixels.
type renderCache struct {
	entries []cachedView // least recently used first
	bytes   int
}

func (c *renderCache) get(key renderKey) (renderedView, bool) {
	for i, entry := range c.entries {
		if entry.key == key {
			copy(c.entries[i:], c.entries[i+1:])
			c.entries[len(c.entries)-1] = entry
			return entry.value, true
		}
	}
	return renderedView{}, false
}

func (c *renderCache) remember(key renderKey, value renderedView) {
	size := cap(value.image.Pix)
	if size > maxCachedViewBytes {
		return
	}
	for c.bytes+size > maxCachedViewBytes || len(c.entries) == maxCachedViews {
		c.bytes -= cap(c.entries[0].value.image.Pix)
		copy(c.entries, c.entries[1:])
		c.entries[len(c.entries)-1] = cachedView{}
		c.entries = c.entries[:len(c.entries)-1]
	}
	c.entries = append(c.entries, cachedView{key, value})
	c.bytes += size
}

func (c *renderCache) render(ctx context.Context, key renderKey, revision pilot.Revision) (renderedView, error) {
	if err := ctx.Err(); err != nil {
		return renderedView{}, err
	}
	if value, found := c.get(key); found {
		return value, nil
	}
	var img *image.NRGBA
	if key.scope.Kind == "mark" || key.scope.Kind == "shape" {
		rendered, err := pilot.Observe(ctx, revision, key.scope)
		if err != nil {
			return renderedView{}, err
		}
		img = rendered.Isolated
	} else if key.scope.Kind == "motion" {
		var err error
		img, _, err = pilot.RenderMotionPart(ctx, revision, key.scope.ID)
		if err != nil {
			return renderedView{}, err
		}
	} else {
		var err error
		img, err = pilot.RenderContext(ctx, revision, key.mode, key.scope.ID)
		if err != nil {
			return renderedView{}, err
		}
	}
	value := renderedView{img, pilot.RenderDigest(revision.Profile, img)}
	if err := ctx.Err(); err != nil {
		return renderedView{}, err
	}
	c.remember(key, value)
	return value, nil
}
