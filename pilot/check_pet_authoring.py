"""Exercise real MCP project writes in a fresh folder. Does not touch the original examples."""
import argparse
from copy import deepcopy
from hashlib import sha256
import json
from pathlib import Path
from uuid import uuid4
from zipfile import ZipFile

from agent_workbench import Workspace, make_server


def check(engine, out):
    root = Path(__file__).resolve().parents[1]
    out.mkdir(parents=True, exist_ok=False)
    workspace = Workspace(out, out / "checks", engine)
    api = make_server(workspace)
    results = {}

    def save(path, data):
        path.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding="utf8")

    def call(name, **kw):
        return api._tool_manager.get_tool("workbench_" + name).fn(**kw)

    def restore(project, base, source):
        args = dict(project=project, project_id=base["project_id"], request_id=uuid4().hex,
                    base=base["revision"], source=source["revision"])
        call("restore_revision", **args)
        call("restore_revision", **args)
        now = call("inspect", project=project)
        assert now["revision"]["number"] == base["revision"]["number"]+1
        assert now["inochi_rig"] == source["inochi_rig"]
        return now

    for name, support, ornament, point in [
        ("shell-notes", "a7b430", "cc8567", [.075, .81]),
        ("tide-light", "d326da", "1f9669", [.3, .8]),
    ]:
        plan = json.loads((root / "examples" / name / "plan.json").read_bytes())
        project = str(out / name)
        src = out / (name + ".json")
        save(src, plan)
        workspace.run("init", "-plan", src, project)
        before = call("inspect", project=project)
        clean = call("preview_pet_repair", project=project)
        assert clean["status"] == "no_candidate" and clean["risks_before"] == 0

        def part(prefix):
            return next(p["id"] for p in before["motion_parts"] if p["id"].startswith(prefix))

        template = call("preview_pet_accessory", project=project, parts={"support": part(support),
                        "ornament": part(ornament)}, anchor=point, strength=.14)
        assert call("inspect", project=project)["revision"] == before["revision"]
        call("commit", project=project, proposal=template["proposal_path"])
        revised = call("inspect", project=project)
        assert template["assignment"]["parameter_id"] in {p["id"] for p in revised["inochi_rig"]["parameters"]}
        new = call("export_pet", project=project)
        assert Path(new["path"]).read_bytes() == Path(template["preview"]["path"]).read_bytes()
        take = json.loads(Path(template["motion"]["timeline"]).read_bytes())
        swing = template["assignment"]["parameter"]
        values = [frame["pose"].get(swing, [0, 0])[0] for frame in take["frames"]]
        assert min(values) < -.2 and max(values) > .9
        restored = restore(project, revised, before)
        results[name] = {"template": template, "restored": restored["revision"]}
        save(out / "results.json", results)
        print(name, "template, compile, replay and restore passed", flush=True)

    # Deliberately fold independent 1D and 2D fields in a disposable copy.
    damaged = json.loads((root / "examples/shell-notes/plan.json").read_bytes())
    rig = damaged["inochi_rig"]
    for parameter in ("HairSway", "BowFollow"):
        field = next(p for p in rig["parameters"] if p["name"] == parameter)["deformations"][0]
        key = field["offsets_xy_px"][-1]
        key[0] = [240, 190]
    src = out / "fault-injection.json"
    save(src, damaged)
    project = str(out / "repair")
    workspace.run("init", "-plan", src, project)
    before = call("inspect", project=project)
    candidate = call("preview_pet_repair", project=project)
    assert candidate["risks_before"] >= 2 and not candidate["risks_after"], candidate
    assert {c["parameter_id"] for c in candidate["changes"]} == {"HairSway", "BowFollow"}
    assert all(change["method"] == "local_median" and len(change["vertices"]) == 1
               for change in candidate["changes"])
    assert call("inspect", project=project)["revision"] == before["revision"]
    call("commit", project=project, proposal=candidate["proposal_path"])
    fixed = call("inspect", project=project)
    again = call("preview_pet_repair", project=project)
    assert again["status"] == "no_candidate" and again["risks_before"] == 0
    expected = deepcopy(before["inochi_rig"])
    for old, new in zip(expected["parameters"], fixed["inochi_rig"]["parameters"], strict=True):
        if old["id"] in ("HairSway", "BowFollow"):
            old["deformations"] = new["deformations"]
    assert expected == fixed["inochi_rig"]
    restored = restore(project, fixed, before)
    model = call("export_pet", project=project)
    with ZipFile(model["path"]) as z:
        assert sha256(z.read("model.inp")).hexdigest() == json.loads(Path(candidate["before"]).read_bytes())["model_sha256"]
    results["repair"] = {"candidate": candidate, "restored": restored["revision"]}
    save(out / "results.json", results)
    print("repair, re-audit, exact model restore passed", candidate["comparison"]["first_frame"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("engine", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    check(args.engine.resolve(), args.out.resolve())
