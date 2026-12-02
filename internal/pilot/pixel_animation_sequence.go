package pilot

import (
	"context"
	"errors"
	"fmt"
)

// PixelSequenceSegment selects a tagged action or an inclusive one-based range.
// Repeat applies to the resulting segment including its authored playback order.
type PixelSequenceSegment struct {
	Action     string `json:"action,omitempty"`
	FrameRange []int  `json:"frame_range,omitempty"`
	Repeat     int    `json:"repeat,omitempty"`
}

// JoinSequence builds a separate, finite, editable animation. SourceFrames
// maps each output frame back to its one-based original frame.
func (p *PixelAnimation) JoinSequence(ctx context.Context, name string, segments []PixelSequenceSegment) (*PixelAnimation, []int, error) {
	if !validTimelineName(name) || len(segments) == 0 || len(segments) > 512 {
		return nil, nil, errors.New("请填写拼接名称，并选择至少一段动作或帧范围。")
	}
	var sequence []int
	var frames []PixelFrame
	for i, segment := range segments {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		action, err := p.sequenceAction(segment)
		if err != nil {
			return nil, nil, fmt.Errorf("第 %d 段：%w", i+1, err)
		}
		order := action.PlaybackFrames()
		passes, tail := action.PlaybackPasses()
		length := len(order)*passes + tail
		repeats := max(1, segment.Repeat)
		if length < 1 || repeats > (512-len(frames))/length {
			return nil, nil, errors.New("拼接动画最多可保存 512 帧。")
		}
		appendFrames := func(indices []int) {
			for _, index := range indices {
				sequence = append(sequence, index+1)
				frames = append(frames, p.Frames[index])
			}
		}
		for range repeats {
			for range passes {
				appendFrames(order)
			}
			appendFrames(order[:tail])
		}
	}
	result := &PixelAnimation{Size: p.Size, Layers: p.Layers, Frames: frames, flatLayerLocks: p.flatLayerLocks,
		Actions: []PixelAction{{Name: name, To: len(frames) - 1}}}
	if p.asepriteSource != nil {
		data, err := p.sequenceAseprite(ctx, result, sequence)
		if err != nil {
			return nil, nil, err
		}
		result.asepriteSource = data
	}
	return result, sequence, nil
}

func (p *PixelAnimation) sequenceAction(segment PixelSequenceSegment) (PixelAction, error) {
	if segment.Repeat < 0 {
		return PixelAction{}, errors.New("重复次数须至少为 1。")
	}
	if segment.Action == "" && len(segment.FrameRange) == 2 {
		return p.FrameRange(segment.FrameRange[0], segment.FrameRange[1])
	}
	if segment.Action == "" || len(segment.FrameRange) != 0 {
		return PixelAction{}, errors.New("每段请选择一个动作，或填写起止帧。")
	}
	for _, action := range p.Actions {
		if action.Name == segment.Action {
			return action, nil
		}
	}
	return PixelAction{}, fmt.Errorf("找不到动作 %q。", segment.Action)
}
