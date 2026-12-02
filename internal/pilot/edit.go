package pilot

import (
	"fmt"
	"reflect"
	"slices"
)

func (p *Project) SetIris(side, color string) error {
	if side != "left" && side != "right" {
		return fmt.Errorf("eye must be left or right")
	}
	if _, err := parseColor(color); err != nil {
		return err
	}
	return p.changeMark(side+"-eye-iris", "set "+side+" iris color", func(mark Mark) (Mark, error) {
		mark.Color = color
		return mark, nil
	})
}

func (p *Project) RetouchShade(id, path string) error {
	if _, err := parsePath(path); err != nil {
		return err
	}
	return p.changeMark(id, "retouch masked shade", func(mark Mark) (Mark, error) {
		if mark.Stage != Shade || mark.Clip == "" {
			return Mark{}, fmt.Errorf("retouch requires a masked shade operation")
		}
		mark.OverridePath = path
		return mark, nil
	})
}

func (p *Project) changeMark(id, request string, change func(Mark) (Mark, error)) error {
	old, err := p.Find("")
	if err != nil {
		return err
	}
	if err := old.checkFrozen(); err != nil {
		return err
	}
	index := 0
	for i, layer := range old.Layers {
		for j, mark := range layer.Marks {
			if mark.ID == id {
				changed, err := change(mark)
				if err != nil || reflect.DeepEqual(changed, mark) {
					return err
				}
				next := p.next(old, Edit{Request: request})
				next.Layers = slices.Clone(old.Layers)
				next.Layers[i].Marks = slices.Clone(layer.Marks)
				next.Layers[i].Marks[j] = changed
				if err := next.updateOperation(index, changed); err != nil {
					return err
				}
				p.accept(next)
				return nil
			}
			index++
		}
	}
	return fmt.Errorf("operation %q not found", id)
}

func (p *Project) AddPin() error {
	old, err := p.Find("")
	if err != nil {
		return err
	}
	if err := old.checkFrozen(); err != nil {
		return err
	}
	for _, layer := range old.Layers {
		if layer.ID == "coat-pin" {
			return nil
		}
	}
	pin := Layer{ID: "coat-pin", Name: "衣肩潮汐别针", Marks: []Mark{
		paint("pin-line", Lineart, "M 337 481 Q 352 483 367 475 L 361 491 L 348 498 Z", "#233837"),
		paint("pin-fill", Base, "M 340 483 Q 353 485 364 478 L 359 489 L 348 496 Z", "#dbab69"),
		paint("pin-inset", Shade, "M 347 486 Q 353 486 359 482 L 356 489 L 350 492 Z", "#785e56"),
	}}
	next := p.next(old, Edit{Request: "add one-sided tide pin"})
	next.Layers = append(slices.Clone(old.Layers), pin)
	for _, mark := range pin.Marks {
		op, err := resolve(next, mark)
		if err != nil {
			return err
		}
		next.Frozen = append(next.Frozen, op)
		next.Edit.Recomputed = append(next.Edit.Recomputed, op.ID)
	}
	if err := next.checkFrozen(); err != nil {
		return err
	}
	p.accept(next)
	return nil
}
