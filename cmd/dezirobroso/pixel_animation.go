package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func exportPixelSequence(ctx context.Context, input, recipe, out string) error {
	if recipe == "" || out == "" {
		return errors.New("E_SCHEMA: pixel-sequence requires -recipe JSON and -out FILE")
	}
	file, err := os.Open(recipe)
	if err != nil {
		return err
	}
	defer file.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("E_RESOURCE_LIMIT: pixel sequence recipe exceeds 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	decoder.DisallowUnknownFields()
	var plan struct {
		Name     string                       `json:"name"`
		Segments []pilot.PixelSequenceSegment `json:"segments"`
	}
	if err := decoder.Decode(&plan); err != nil {
		return err
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("E_SCHEMA: pixel sequence recipe must contain one JSON object")
	}
	original, err := pilot.OpenPixelAnimation(ctx, input)
	if err != nil {
		return err
	}
	sequence, sourceFrames, err := original.JoinSequence(ctx, plan.Name, plan.Segments)
	if err != nil {
		return err
	}
	report, err := workspace.ExportPixelAnimation(ctx, sequence, "aseprite", out)
	if err != nil {
		return err
	}
	return printJSON(struct {
		workspace.PixelAnimationExport
		SourceFrames []int `json:"source_frames"`
	}{report, sourceFrames})
}

func readPixelTimings(path string) ([]pilot.PixelFrameTiming, error) {
	const maxBytes = 64 << 10
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("E_RESOURCE_LIMIT: frame timing file exceeds 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var timings []pilot.PixelFrameTiming
	if err := decoder.Decode(&timings); err != nil || timings == nil {
		return nil, errors.New("E_SCHEMA: -timings requires an array of frame and duration_ms objects")
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errors.New("E_SCHEMA: -timings requires one JSON array")
	}
	return timings, nil
}
