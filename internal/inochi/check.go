package inochi

import (
	"bytes"
	"dezirobroso/internal/rigreview"
	"fmt"
)

// CheckedApply audits the actual candidate before it can be saved by the
// editor. This includes interior points between the authored keys.
func (m *Model) CheckedApply(recipe Recipe) (*Model, error) {
	next, err := m.Apply(recipe)
	if err != nil {
		return nil, err
	}
	for _, c := range recipe.Changes {
		if c.Field != "vertex" && c.Field != "deform" && c.Field != "grid" {
			continue
		}
		report, err := rigreview.AuditReader(bytes.NewReader(next.data))
		if err != nil {
			return nil, err
		}
		if report.Risks != 0 {
			return nil, fmt.Errorf("修改未写入。%s", report.Summary())
		}
		break
	}
	return next, nil
}
