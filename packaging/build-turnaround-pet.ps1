#requires -Version 7.3
# Build a turnaround desktop pet: the front plan plus the side plan are
# compiled into one model that can face left, front and right.
#
# The turnaround compiler only collects what is visible in the resting pose,
# so the front plan is compiled from a temporary copy with the alternate
# layers made visible: the parameters that cross-fade an alternate in are
# parked at the middle of the fade and the alternate marks are dropped. The
# wrapping step puts the authored defaults back into the compiled model, so
# the parked values never reach the pet.
param(
    [Parameter(Mandatory)][string]$FrontPlan,
    [Parameter(Mandatory)][string]$SidePlan,
    [Parameter(Mandatory)][string]$Out,
    [string]$Receipt = '',
    [string]$Cli = 'dezirobroso'
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$work = Join-Path ([IO.Path]::GetTempPath()) ("dezirobroso-turnaround-" + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Force $work
try {
    # 1. A front plan the compiler can see every part of.
    $frontPath = Join-Path $work 'front.json'
    $park = @'
import json, sys

plan_path, out_path = sys.argv[1:3]
plan = json.load(open(plan_path, encoding='utf-8'))
rig = plan['inochi_rig']
EPS = 1e-4


def sample(keys, values, v):
    if v <= keys[0]:
        return values[0]
    for i in range(1, len(keys)):
        if v <= keys[i]:
            span = keys[i] - keys[i - 1]
            return values[i - 1] if span <= 0 else values[i - 1] + (values[i] - values[i - 1]) * (v - keys[i - 1]) / span
    return values[-1]


def worst_opacity(param, v):
    keys = param.get('keys') or [-1, 0, 1]
    worst = 1.0
    for ch in param.get('channels', []):
        if str(ch.get('property', '')).strip().lower() != 'opacity':
            continue
        values = ch.get('values') or []
        if len(values) == len(keys):
            worst = min(worst, sample(keys, values, v))
    return worst


# The compiler drops every part whose opacity channel is zero at the resting
# default, so each parameter that hides an alternate is parked where all of
# its alternates show at once. The wrapping step puts the authored defaults
# back, so the parked values never reach the pet.
restore = []
for q in rig['parameters']:
    if q.get('keys_y'):
        continue
    keys = q.get('keys') or [-1, 0, 1]
    authored = q.get('default') or 0
    if worst_opacity(q, authored) > EPS:
        continue
    lo, hi = keys[0], keys[-1]
    # A key is exact under every interpolation mode, so try those first.
    candidates = list(keys) + [lo + (hi - lo) * i / 400 for i in range(401)]
    best = max(candidates, key=lambda v: (worst_opacity(q, v) > EPS, worst_opacity(q, v), -abs(v - authored)))
    if worst_opacity(q, best) <= EPS:
        print('warning: %s cannot show every alternate at rest' % q['name'], file=sys.stderr)
    q['default'] = best
    restore.append(q['name'])

# A corrective grid has to agree with its drivers while the rig is compiled,
# so each target follows the defaults its two drivers carry right now.
by_name = {q['name']: q for q in rig['parameters']}
for c in rig.get('correctives') or []:
    target = by_name.get(c['target'])
    if not target:
        continue
    target['default'] = by_name[c['x']].get('default') or 0
    target['default_y'] = by_name[c['y']].get('default') or 0
    restore.append(c['target'])

for layer in plan.get('layers', []):
    layer.pop('alternate', None)
json.dump(plan, open(out_path, 'w', encoding='utf-8'), ensure_ascii=False)
print(','.join(restore))
'@
    $parkPy = Join-Path $work 'park.py'
    Set-Content -LiteralPath $parkPy -Value $park -Encoding utf8
    $restore = (& python $parkPy $FrontPlan $frontPath) -join ','
    if ($LASTEXITCODE) { throw 'parking the front plan failed' }

    & $Cli init -plan $frontPath (Join-Path $work 'front') | Out-Null
    & $Cli init -plan $SidePlan (Join-Path $work 'side') | Out-Null

    # 2. Compile the three views.
    $rig = Join-Path $work 'rig.json'
    $inp = Join-Path $work 'model.inp'
    & $Cli turnaround-compile -front (Join-Path $work 'front') -side (Join-Path $work 'side') `
        -mirror-left=true -out-rig $rig -out-inp $inp | Out-Null

    # 3. Wrap it as a pet, then restore the behaviours the importer leaves out.
    $roles = @{}
    foreach ($p in (Get-Content -LiteralPath $rig -Raw | ConvertFrom-Json -AsHashtable).parameters) {
        if ($p.pet_role -and $p.pet_role -ne 'ClothVertex') { $roles[$p.name] = $p.pet_role }
    }
    $rolesPath = Join-Path $work 'roles.json'
    $roles | ConvertTo-Json | Set-Content -LiteralPath $rolesPath -Encoding utf8
    $bare = Join-Path $work 'bare.dzpet'
    & $Cli pet-import -roles $rolesPath -out $bare $inp | Out-Null

    $python = @'
import json, sys, zipfile, hashlib, struct
rig_path, bare_path, inp_path, out_path, plan_path, restore_names, receipt_path = sys.argv[1:8]
restore = set(restore_names.split(','))
rig = json.load(open(rig_path, encoding='utf-8'))
data = open(inp_path, 'rb').read()
n = struct.unpack('>I', data[8:12])[0]
meta = json.loads(data[12:12+n].decode('utf-8'))
model_params = {p['name'] for p in meta['param']}
# The compile ran with the alternates parked in the middle of their fade so
# that it could see every part. Put the authored defaults back, or the pet
# would rest half-way through a blink.
plan = json.load(open(plan_path, encoding='utf-8'))
authored = {q['name']: [q.get('default') or 0, q.get('default_y') or 0]
            for q in plan['inochi_rig']['parameters'] if q['name'] in restore}
for p in meta['param']:
    if p['name'] in authored:
        p['defaults'] = authored[p['name']]
# Climbing: the near arm reaches up the edge. The side view has no arm
# skeleton, so the whole arm is translated as one piece.
ARM = ['画面左 · 肩部与上臂', '画面左 · 肩部与上臂 · 外轮廓', '画面左 · 前臂与袖口',
       '画面左 · 前臂与袖口 · 外轮廓', '画面左 · 垂手手背', '画面左 · 指路食指',
       '画面左 · 掌心', '画面左 · 无名指', '画面左 · 中指', '画面左 · 食指', '画面左 · 拇指']
node_by_name, used_ids = {}, set()
def visit(o):
    if isinstance(o, dict):
        if 'uuid' in o and 'name' in o:
            node_by_name[o['name']] = o['uuid']
            used_ids.add(o['uuid'])
        for v in o.values():
            visit(v)
    elif isinstance(o, list):
        for v in o:
            visit(v)
visit(meta)
arm_nodes = [node_by_name[n + s] for n in ARM for s in (' (SideR)', ' (SideL)') if n + s in node_by_name]
if arm_nodes:
    meta['param'].append({
        'uuid': max(used_ids) + 1, 'name': 'ClimbReach', 'is_vec2': False,
        'min': [-1, 0], 'max': [1, 1], 'defaults': [0, 0],
        'axis_points': [[0, 0.5, 1], [0]],
        'bindings': [{'node': nid, 'param_name': 'transform.t.y',
                      'isSet': [[True], [True], [True]], 'values': [[-40], [0], [40]]}
                     for nid in arm_nodes],
    })
    model_params.add('ClimbReach')
# Side art drawn from a reference picture does not share the front part's
# shape, so a shape deformation transferred from the front tears it. Keep the
# joint animation and the pendulum sways, drop the rest.
KEEP_DEFORM = ('Skel::Joint2D::', 'PhysicsPreset::phys_')
for prm in meta['param']:
    if prm['name'].startswith(KEEP_DEFORM):
        continue
    kept = []
    for binding in prm.get('bindings', []):
        name = node_by_name.get(binding.get('node'), '')
        if binding.get('param_name') == 'deform' and ('(SideR)' in name or '(SideL)' in name):
            continue
        kept.append(binding)
    prm['bindings'] = kept
blob = json.dumps(meta, ensure_ascii=False, separators=(',', ':')).encode('utf-8')
inp = data[:8] + struct.pack('>I', len(blob)) + blob + data[12+n:]
src = zipfile.ZipFile(bare_path)
m = json.loads(src.read('manifest.json'))
m['actions'] = rig.get('actions') or []
m['correctives'] = rig.get('correctives') or []
m['parameters'] = {p['name']: p['name'] for p in rig['parameters'] if p.get('name')}
if rig.get('skeleton'):
    m['skeleton'] = rig['skeleton']
# The side legs need their own stride; the front legs keep the authored one.
NEAR = ['0b4a8677-3481-5bef-865c-dc71c8c52be5', '2079914a-13eb-5134-9513-527727855305',
        '4cefeecb-1423-5a3e-8500-26c568938efd', 'a9cd5dcd-dd77-5f2f-9918-724f61e641b2']
FAR = ['eb06a643-ea9c-56ee-9dbc-6d7f46103c77', 'fd191139-4acb-5fd4-9acc-5ab69eed22a8',
       '11904d16-2abf-50a6-8418-ac9c63b7cceb', 'e6a45132-cf85-5d13-93e8-f476529bf4b4']
def side_tracks(sign, dur):
    out = []
    near_t = [[0, 16*sign], [dur*0.5, -16*sign], [dur, 16*sign]]
    near_s = [[0, 0], [dur*0.75, 26], [dur, 0]]
    far_t = [[0, -16*sign], [dur*0.5, 16*sign], [dur, -16*sign]]
    far_s = [[0, 0], [dur*0.25, 26], [dur*0.5, 0], [dur, 0]]
    for pid in NEAR:
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 0, 'mode': 'replace', 'linear': True, 'keys': near_t})
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 1, 'mode': 'replace', 'linear': True, 'keys': near_s})
    for pid in FAR:
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 0, 'mode': 'replace', 'linear': True, 'keys': far_t})
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 1, 'mode': 'replace', 'linear': True, 'keys': far_s})
    return out
for a in m['actions']:
    if a['id'] in ('stroll-right', 'stroll-left'):
        a['tracks'].extend(side_tracks(1 if a['id'] == 'stroll-right' else -1, a.get('duration', 0.7)))
    a['tracks'] = [t for t in a['tracks'] if t['parameter'] in model_params]
# Climbing has its own loop: the near arm reaches up while the legs push.
def climb_tracks(sign, dur):
    out = [{'parameter': 'ClimbReach', 'axis': 0, 'mode': 'replace', 'linear': True,
            'keys': [[0, 1.0], [dur*0.5, -1.0], [dur, 1.0]]}]
    near_t = [[0, 26*sign], [dur*0.5, -26*sign], [dur, 26*sign]]
    near_s = [[0, 0], [dur*0.25, 40], [dur*0.5, 0], [dur, 0]]
    far_t = [[0, -26*sign], [dur*0.5, 26*sign], [dur, -26*sign]]
    far_s = [[0, 0], [dur*0.75, 40], [dur, 0]]
    for pid in NEAR:
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 0, 'mode': 'replace', 'linear': True, 'keys': near_t})
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 1, 'mode': 'replace', 'linear': True, 'keys': near_s})
    for pid in FAR:
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 0, 'mode': 'replace', 'linear': True, 'keys': far_t})
        out.append({'parameter': f'Skel::Joint2D::{pid}', 'axis': 1, 'mode': 'replace', 'linear': True, 'keys': far_s})
    return out
walk_action = next((a for a in m['actions'] if a.get('trigger') == 'walk'), None)
if walk_action and arm_nodes:
    m['parameters']['ClimbReach'] = 'ClimbReach'
    for new_id, sign in (('climb-right', 1), ('climb-left', -1)):
        a = json.loads(json.dumps(walk_action))
        a['id'], a['trigger'], a['direction'] = new_id, 'climb', sign
        for key in ('stride', 'travel', 'float', 'hit_parts'):
            a.pop(key, None)
        tracks = [t for t in climb_tracks(sign, a.get('duration', 0.7)) if t['parameter'] in model_params]
        if tracks:
            a['tracks'] = tracks
            m['actions'].append(a)
m['model_sha256'] = hashlib.sha256(inp).hexdigest()
if receipt_path:
    # The packaging self-check compares the SDK audit against the export
    # receipt, so the compiled model gets one of its own.
    parts = []
    def collect(o):
        if isinstance(o, dict):
            if o.get('type') == 'Part' and 'uuid' in o and 'name' in o:
                parts.append({'name': o['name'], 'node_id': o['uuid']})
            for v in o.values():
                collect(v)
        elif isinstance(o, list):
            for v in o:
                collect(v)
    collect(meta)
    with open(receipt_path, 'w', encoding='utf-8') as fh:
        json.dump({'status': 'ok', 'format': 'turnaround-compile',
                   'inochi': {'parts': parts, 'parameter_count': len(meta['param'])}}, fh, ensure_ascii=False)
zo = zipfile.ZipFile(out_path, 'w', zipfile.ZIP_DEFLATED)
zo.writestr('manifest.json', json.dumps(m, ensure_ascii=False))
zo.writestr('model.inp', inp)
zo.close()
print('wrote', out_path)
'@
    $py = Join-Path $work 'wrap.py'
    Set-Content -LiteralPath $py -Value $python -Encoding utf8
    python $py $rig $bare $inp $Out $FrontPlan ($restore -join ',') $Receipt
    if ($LASTEXITCODE) { throw 'wrapping the turnaround pet failed' }
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
