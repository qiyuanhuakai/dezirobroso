#!/usr/bin/env bash
# Linux x86_64, X11/GLX. Builds in a separate tree so DUB cannot reuse Windows objects.
set -euo pipefail
dest=$(realpath -m "${1:?pass a new destination directory}")
repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
[[ $(uname -sm) == "Linux x86_64" && ! -e "$dest" ]] || { echo 'Expected Linux x86_64 and a new directory' >&2; exit 1; }
for cmd in go gcc git ld ldc2 dub python3 Xvfb xvfb-run; do command -v "$cmd" >/dev/null; done
export DUB_HOME="${DUB_HOME:-$HOME/.dub}" DC=ldc2 CGO_ENABLED=1
unset DEZIROBROSO_INOCHI_RUNTIME
work="$dest/build"
bin="$dest/Dezirobroso-Pets"
mkdir -p "$work/native/inochi/source" "$work/out/inochi-sdk" "$bin/licenses/go" "$bin/licenses/inochi2d"
sdk="$work/out/inochi-sdk/stable"
upstream=https://github.com/Inochi2D/inochi2d.git
if [[ -d out/inochi-sdk/stable/.git ]]; then upstream="file://$repo/out/inochi-sdk/stable"; fi
git clone -q --depth 1 --branch v0.8.7 "$upstream" "$sdk"
[[ $(git -C "$sdk" rev-parse HEAD) == e2235f6f29688d4013a0eec116a37ec8af8f1fb5 ]]
cp native/inochi/dub.{sdl,selections.json} "$work/native/inochi/"
cp native/inochi/source/app.d "$work/native/inochi/source/"
if [[ ! -d "$DUB_HOME/packages/gitver/1.7.2" ]]; then dub fetch gitver@1.7.2; fi
(cd "$work/native/inochi" && dub build --compiler=ldc2 --build=release)
cp "$work/out/inochi-sdk/dezirobroso-inochi" "$bin/"
go build -trimpath -o "$bin/dezirobroso-pet" ./cmd/dezirobroso-pet
go build -trimpath -o "$bin/dezirobroso" ./cmd/dezirobroso
cp "$(go env GOROOT)"/{LICENSE,PATENTS} "$bin/licenses/go/"
cp "$sdk/LICENSE" "$bin/licenses/inochi2d/Inochi2D-v0.8.7.txt"
cp "$(dirname "$(realpath "$(command -v ldc2)")")/../LICENSE" "$bin/licenses/inochi2d/LDC.txt"
cp packaging/apache-2.0.txt "$bin/licenses/inochi2d/"
python3 - "$bin/licenses/inochi2d" <<'PY'
import json, os, shutil, sys
from pathlib import Path
for package, version in json.loads(Path("native/inochi/dub.selections.json").read_bytes())["versions"].items():
    folder = Path(os.environ["DUB_HOME"], "packages", package, version, package)
    notice = next(f for f in folder.glob("LICENSE*") if f.is_file())
    shutil.copyfile(notice, Path(sys.argv[1], f"{package}-{version}.txt"))
PY
for n in shell-notes tide-light; do
    out="$bin/$n"
    mkdir "$out"
    cp "examples/$n/plan.json" "$out/"
    "$bin/dezirobroso" init -plan "$out/plan.json" "$out/project" > "$dest/$n-init.json"
    "$bin/dezirobroso" export -format dzpet -scale 2 -out "$out/$n.dzpet" "$out/project" > "$dest/$n-package.json"
    "$bin/dezirobroso-pet" -demo "$out/demo.json" "$out/$n.dzpet"
    "$bin/dezirobroso" rig-audit -timeline "$out/demo.json" "$out/$n.dzpet" > "$out/combined.json"
    xvfb-run -a "$bin/dezirobroso" rig-audit -sdk -timeline "$out/demo.json" "$out/$n.dzpet" > "$out/sdk-geometry.json"
    python3 - "$out/combined.json" "$out/sdk-geometry.json" "$dest/$n-package.json" <<'PY'
import json, sys
a=json.load(open(sys.argv[1]))
if a["frames"] != 180 or a["at_risk_samples"] or not a["triangle_samples"]:
    raise SystemExit("Unexpected replay or combined fold")
sdk = json.load(open(sys.argv[2]))
parts = json.load(open(sys.argv[3]))["inochi"]["parts"]
if (sdk["drawable_parts"] != len(parts) or sdk["degenerate_rest_triangles"]
        or sdk["at_risk_samples"] or not sdk["triangle_samples"]
        or any(sdk[k] != a[k] for k in ("frames", "timeline_sha256", "desktop_controls_sha256", "model_sha256"))):
    raise SystemExit("Unexpected SDK mesh coverage or fold")
PY
    bash packaging/check-pet-x11.sh "$bin/dezirobroso-pet" "$out/$n.dzpet" 2>&1 | tee "$out/x11-test.txt"
done
DEZIROBROSO_INOCHI_RUNTIME="$bin/dezirobroso-inochi" DEZIROBROSO_PICK_EXAMPLES="$bin" DEZIROBROSO_PICK_OUTPUT="" \
    xvfb-run -a go test -count=1 -v -run '^(TestExamplePicking|TestMaskStack)$' ./internal/petpack
cp examples/shell-notes/shell-notes.svg "$bin/shell-notes/"
cp packaging/pets-linux.txt "$bin/README.txt"
tar -C "$dest" -czf "$dest/Dezirobroso-Pets-Linux-x86_64-X11.tar.gz" Dezirobroso-Pets
