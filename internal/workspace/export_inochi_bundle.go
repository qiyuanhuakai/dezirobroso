package workspace

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"dezirobroso/internal/pilot"
)

const InochiBundleProfile = "inochi2d-0.8-stream-v1"

const inochiBundleGuide = `# Inochi2D 虚拟直播模型

1. 解压后，在 Inochi Session 0.8 中打开 model.inp。
2. 在 Session 中添加与模型映射相应的追踪来源。manifest.json 的 tracking 记录模型监听的表情系数或骨骼角度。导出时未提供追踪映射的模型可以预览静止姿态。
3. 在 Windows OBS 中添加 Spout2 Capture 来源，选择 Inochi Session 的画面，并选择「Premultiplied Alpha」以保留透明边缘。多显卡机器上，请让两个程序使用同一张显卡。
4. 在 OBS 预览中核对动作、构图和背景，再使用自己的直播平台配置。

manifest.json 记录了源工程版本和 model.inp 的 SHA-256，可用于核对模型是否与本次导出一致。

[Inochi2D 下载](https://inochi2d.com/download/) · [OBS Spout2 插件](https://github.com/Off-World-Live/obs-spout2-plugin)
`

func buildInochiBundle(title string, export ExportReport, rig pilot.InochiRig, model []byte) ([]byte, error) {
	if title == "" {
		title = "Dezirobroso"
	}
	type track struct {
		Parameter string `json:"parameter"`
		pilot.InochiTracking
	}
	tracking := make([]track, 0, export.Inochi.Tracking)
	for _, parameter := range rig.Parameters {
		if parameter.Tracking != nil {
			source := *parameter.Tracking
			if source.Kind == "" {
				source.Kind = "blendshape"
			}
			tracking = append(tracking, track{Parameter: parameter.Name, InochiTracking: source})
		}
	}
	manifest, err := json.MarshalIndent(struct {
		Schema       string              `json:"schema"`
		Title        string              `json:"title"`
		Model        string              `json:"model"`
		ModelProfile string              `json:"model_profile"`
		ModelSHA256  string              `json:"model_sha256"`
		ProjectID    string              `json:"project_id,omitempty"`
		RevisionID   string              `json:"revision_id"`
		Revision     *RevisionRef        `json:"revision,omitempty"`
		Tracking     []track             `json:"tracking"`
		ModelDetails *pilot.InochiReport `json:"model_details"`
	}{
		Schema: InochiBundleProfile, Title: title, Model: "model.inp",
		ModelProfile: pilot.InochiProfile, ModelSHA256: fmt.Sprintf("%x", sha256.Sum256(model)),
		ProjectID: export.ProjectID, RevisionID: export.RevisionID, Revision: export.Revision,
		Tracking: tracking, ModelDetails: export.Inochi,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, entry := range []struct {
		name   string
		method uint16
		data   []byte
	}{
		{"model.inp", zip.Store, model},
		{"manifest.json", zip.Deflate, append(manifest, '\n')},
		{"README.md", zip.Deflate, []byte(inochiBundleGuide)},
	} {
		file, err := writer.CreateHeader(&zip.FileHeader{Name: entry.name, Method: entry.method})
		if err != nil {
			return nil, err
		}
		if _, err := file.Write(entry.data); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}
