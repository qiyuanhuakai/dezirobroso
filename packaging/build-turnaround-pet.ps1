#requires -Version 7.3
# Build a turnaround desktop pet: the front plan plus the side plan are
# compiled into one model that can face left, front and right.
#
# The turnaround compiler only collects what is visible in the resting pose,
# so the front plan is compiled from a temporary copy with the alternate
# layers made visible and the corrective drivers removed.
param(
    [Parameter(Mandatory)][string]$FrontPlan,
    [Parameter(Mandatory)][string]$SidePlan,
    [Parameter(Mandatory)][string]$Out,
    [string]$Cli = 'dezirobroso'
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$work = Join-Path ([IO.Path]::GetTempPath()) ("dezirobroso-turnaround-" + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Force $work
try {
    # 1. A front plan the compiler can see every part of.
    $front = Get-Content -LiteralPath $FrontPlan -Raw | ConvertFrom-Json -AsHashtable
    $front.inochi_rig.correctives = @()
    $front.inochi_rig.parameters = @($front.inochi_rig.parameters | Where-Object { $_.name -notlike 'Turn*' })
    foreach ($p in $front.inochi_rig.parameters) {
        if ($p.name -in @('Relax', 'BlinkLeft', 'BlinkRight', 'MouthOpen', 'Happy', 'Sweat', 'SparkGlow', 'HeartGlow')) {
            $p.default = 0.5
        }
    }
    foreach ($l in $front.layers) { $l.Remove('alternate') }
    $frontPath = Join-Path $work 'front.json'
    $front | ConvertTo-Json -Depth 100 | Set-Content -LiteralPath $frontPath -Encoding utf8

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
rig_path, bare_path, inp_path, out_path = sys.argv[1:5]
rig = json.load(open(rig_path, encoding='utf-8'))
data = open(inp_path, 'rb').read()
n = struct.unpack('>I', data[8:12])[0]
model_params = {p['name'] for p in json.loads(data[12:12+n].decode('utf-8'))['param']}
src = zipfile.ZipFile(bare_path)
m = json.loads(src.read('manifest.json'))
inp = src.read('model.inp')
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
m['model_sha256'] = hashlib.sha256(inp).hexdigest()
zo = zipfile.ZipFile(out_path, 'w', zipfile.ZIP_DEFLATED)
zo.writestr('manifest.json', json.dumps(m, ensure_ascii=False))
zo.writestr('model.inp', inp)
zo.close()
print('wrote', out_path)
'@
    $py = Join-Path $work 'wrap.py'
    Set-Content -LiteralPath $py -Value $python -Encoding utf8
    python $py $rig $bare $inp $Out
    if ($LASTEXITCODE) { throw 'wrapping the turnaround pet failed' }
} finally {
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
