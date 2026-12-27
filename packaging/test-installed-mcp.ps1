param(
    [Parameter(Mandatory)]
    [string]$InstallDir,
    [Parameter(Mandatory)]
    [string]$Workspace,
    [string]$InochiModel
)

$ErrorActionPreference = 'Stop'
$Workspace = [IO.Path]::GetFullPath($Workspace)
New-Item -ItemType Directory -Path $Workspace | Out-Null
if ($InochiModel) { Copy-Item -LiteralPath $InochiModel -Destination (Join-Path $Workspace 'model.inp') }
Add-Type -AssemblyName System.Drawing
$image = [Drawing.Bitmap]::new(48, 32)
$graphics = [Drawing.Graphics]::FromImage($image)
try {
    $graphics.Clear([Drawing.Color]::Wheat)
    $graphics.FillEllipse([Drawing.Brushes]::SaddleBrown, 10, 6, 26, 20)
    $image.Save((Join-Path $Workspace 'reference.png'), [Drawing.Imaging.ImageFormat]::Png)
} finally {
    $graphics.Dispose()
    $image.Dispose()
}
$motionImage = [Drawing.Bitmap]::new(48, 32)
$motionGraphics = [Drawing.Graphics]::FromImage($motionImage)
try {
    $motionGraphics.Clear([Drawing.Color]::Transparent)
    $motionGraphics.FillRectangle([Drawing.Brushes]::Wheat, 4, 3, 40, 26)
    $motionImage.Save((Join-Path $Workspace 'motion.png'), [Drawing.Imaging.ImageFormat]::Png)
    $motionGraphics.FillRectangle([Drawing.Brushes]::SaddleBrown, 22, 9, 3, 13)
    $motionImage.Save((Join-Path $Workspace 'motion-seam.png'), [Drawing.Imaging.ImageFormat]::Png)
} finally {
    $motionGraphics.Dispose()
    $motionImage.Dispose()
}

$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = Join-Path (Resolve-Path -LiteralPath $InstallDir).Path 'dezirobroso-mcp/dezirobroso-mcp.exe'
$start.WorkingDirectory = $Workspace
$start.ArgumentList.Add('--workspace')
$start.ArgumentList.Add($Workspace)
$start.UseShellExecute = $false
$start.CreateNoWindow = $true
$start.RedirectStandardInput = $true
$start.RedirectStandardOutput = $true
$start.RedirectStandardError = $true
$utf8 = [Text.UTF8Encoding]::new($false)
$start.StandardInputEncoding = $utf8
$start.StandardOutputEncoding = $utf8
$start.StandardErrorEncoding = $utf8
$start.Environment.Clear()
$start.Environment['SystemRoot'] = $env:SystemRoot
$start.Environment['PATH'] = "$env:SystemRoot/System32"
$start.Environment['TEMP'] = $Workspace
$start.Environment['TMP'] = $Workspace

$server = [Diagnostics.Process]::Start($start)
$serverErrors = $server.StandardError.ReadToEndAsync()
$script:messageId = 0

function Send-Message($message) {
    $server.StandardInput.WriteLine((ConvertTo-Json -InputObject $message -Depth 30 -Compress))
    $server.StandardInput.Flush()
}

function Invoke-Message($method, $arguments) {
    $id = ++$script:messageId
    Send-Message @{ jsonrpc = '2.0'; id = $id; method = $method; params = $arguments }
    $read = $server.StandardOutput.ReadLineAsync()
    if (!$read.Wait(180000) -or !$read.Result) { throw "No MCP response to $method" }
    $response = ConvertFrom-Json -AsHashtable -InputObject $read.Result
    if ($response.id -ne $id -or $response.error) { throw "Unexpected MCP response: $($read.Result)" }
    $response.result
}

function Invoke-Tool($name, $arguments) {
    $result = Invoke-Message 'tools/call' @{ name = $name; arguments = $arguments }
    if ($result.isError) { throw "MCP tool $name failed: $($result.content[0].text)" }
    $result.structuredContent
}

try {
    $init = Invoke-Message 'initialize' @{
        protocolVersion = '2025-06-18'; capabilities = @{}
        clientInfo = @{ name = 'dezirobroso-installer-test'; version = '1.0' }
    }
    if ($init.serverInfo.version -ne '0.4.65') {
        throw "Expected MCP ServerVersion 0.4.65, got '$($init.serverInfo.version)'"
    }
    Send-Message @{ jsonrpc = '2.0'; method = 'notifications/initialized' }
    $pythonModules = $server.Modules | Where-Object ModuleName -Match '^python\d*\.dll$'
    if ($pythonModules) {
        throw "Pure-Go MCP unexpectedly loaded Python DLL(s): $($pythonModules.ModuleName -join ', ')"
    }
    $tools = (Invoke-Message 'tools/list' @{}).tools
    if ($tools.Count -ne 40) {
        throw "Expected 40 MCP tools, got $($tools.Count)"
    }
    $capabilities = Invoke-Tool 'workbench_capabilities' @{}
    if (!$capabilities.live_cloth_driver_available -or !$capabilities.inochi_toolkit_available -or !$capabilities.inochi_renderer_available) {
        throw 'MCP did not find the bundled CLI, cloth driver, Inochi2D renderer and Inochi2D toolkit'
    }
    if ((Test-Path -LiteralPath (Join-Path (Resolve-Path -LiteralPath $InstallDir).Path 'dezirobroso-nijilive.exe')) -and !$capabilities.nijilive_renderer_available) {
        throw 'MCP did not report nijilive_renderer_available=true even though dezirobroso-nijilive.exe is installed'
    }
    if (!$capabilities.engine.painting_timeline -or !$capabilities.engine.painting_timeline_explode -or
        !$capabilities.engine.painting_timeline_cursor -or !$capabilities.engine.painting_timeline_variants) {
        throw 'MCP did not report painting_timeline, explode, cursor, and variants capabilities'
    }
    if (!$capabilities.motion_fx -or !$capabilities.head_turn_25d -or !$capabilities.cast_shadows -or
        !$capabilities.prosody_choreograph -or !$capabilities.motion_retarget -or !$capabilities.collision_2d -or
        !$capabilities.engine.motion_fx -or !$capabilities.engine.head_turn_25d -or !$capabilities.engine.cast_shadows -or
        !$capabilities.engine.prosody_choreograph -or !$capabilities.engine.motion_retarget -or !$capabilities.engine.collision_2d) {
        throw 'MCP did not report all six v0.4.30 motion capabilities'
    }
    if (!$capabilities.turnaround_compile -or !$capabilities.side_guide -or !$capabilities.correspondent_mesh -or
        !$capabilities.dzi6_postfx -or !$capabilities.adaptive_remesh -or !$capabilities.rig_doctor -or
        !$capabilities.engine.turnaround_compile -or !$capabilities.engine.side_guide -or !$capabilities.engine.correspondent_mesh -or
        !$capabilities.engine.dzi6_postfx -or !$capabilities.engine.adaptive_remesh -or !$capabilities.engine.rig_doctor) {
        throw 'MCP did not report all six v0.4.31 turnaround & DZI6 capabilities'
    }
    if (!$capabilities.ribbon_mesh -or !$capabilities.physics_preset -or !$capabilities.wind_tunnel -or !$capabilities.fold_shading -or
        !$capabilities.engine.ribbon_mesh -or !$capabilities.engine.physics_preset -or !$capabilities.engine.wind_tunnel -or !$capabilities.engine.fold_shading) {
        throw 'MCP did not report all four v0.4.35 hair/cloth physics capabilities'
    }
    foreach ($flag in @(
        'perspective_grid', 'path_fillet_smooth', 'ribbon_brush',
        'color_balance_selective_lut', 'uv_brush_texture', 'anime_atmosphere_fx',
        'halftone_ramp', 'art_brush', 'path_blend', 'speech_bubble',
        'rich_text_spans', 'resize_canvas', 'palette_audit'
    )) {
        if (!$capabilities[$flag] -or !$capabilities.engine[$flag]) {
            throw "MCP did not report v0.4.37 capability '$flag'"
        }
    }
    foreach ($flag in @(
        'hand_rig', 'vbridger_mouth', 'jelly_eye',
        'joint_cap', 'outfit_packer', 'tier_audit'
    )) {
        if (!$capabilities[$flag] -or !$capabilities.engine[$flag]) {
            throw "MCP did not report v0.4.40 capability '$flag'"
        }
    }
    foreach ($flag in @(
        'split_parity', 'combo_stress', 'rig_mirror', 'corner_synth',
        'part_inpaint', 'structural_audit', 'outfit_merge_inp', 'mcp_profiles',
        'grip_kit', 'prop_ik', 'leg_ik',
        'contact_seam_audit', 'anatomical_rom_guard', 'grasp_taxonomy', 'ballistic_jump',
        'hand_chirality_solver', 'prop_penetration_audit', 'prop_rig_blueprint', 'hand_scale_parity_audit',
        'hand_synth', 'prop_kit_slicer',
        'auto_skin_weights', 'advanced_ik_solver', 'full_trs_bake', 'fullbody_ik', 'pixel_compiler_v2', 'pet_dual_mode_ik',
        'sleeve_map_solver', 'dzi7_skip_readback', 'direct_video_render',
        'inp_sync_to_project', 'auto_split_project_commit'
    )) {
        if (!$capabilities[$flag] -or !$capabilities.engine[$flag]) {
            throw "MCP did not report v0.4.65 capability '$flag'"
        }
    }
    $drawing = Invoke-Tool 'workbench_init_reference_ink' @{
        reference = 'reference.png'; guides = @{ title = '墨线安装测试'; regions = @() }
    }
    if (!$drawing.layer_count -or !(Test-Path -LiteralPath $drawing.plan)) {
        throw 'The bundled reference ink worker produced no editable plan'
    }
    $export = Invoke-Tool 'workbench_export_drawing' @{ project = $drawing.project; format = 'ora' }
    $ora = Invoke-Tool 'workbench_inspect_ora' @{ source = $export.path }
    if (!$ora.layers) { throw 'MCP could not read back the exported ORA' }
    $refAudit = Invoke-Tool 'workbench_ref_audit' @{ project = $drawing.project; reference = 'reference.png' }
    if ($refAudit.status -ne 'ok' -or !(Test-Path -LiteralPath $refAudit.board_path) -or !(Test-Path -LiteralPath $refAudit.report_path)) {
        throw 'MCP reference audit smoke check failed'
    }
    $variants = Invoke-Tool 'workbench_variant' @{ project = $drawing.project; action = 'list' }
    if ($variants.status -ne 'ok' -or $null -eq $variants.catalog) {
        throw 'MCP variant list smoke check failed'
    }
    $replayTimeline = Invoke-Tool 'workbench_replay_timeline' @{
        project = $drawing.project; mode = 'composed'; duration = '2s'; explode = '2s'; include_cues = $true
    }
    if (!$replayTimeline.event_count -or !(Test-Path -LiteralPath $replayTimeline.path) -or !(Test-Path -LiteralPath $replayTimeline.cues_path)) {
        throw 'MCP painting replay timeline generation failed'
    }
    $replayFrame = Invoke-Tool 'workbench_replay_frame' @{
        project = $drawing.project; timeline = $replayTimeline.path; progress = 1.0
    }
    if (!(Test-Path -LiteralPath $replayFrame.file)) {
        throw 'MCP painting replay single-frame scrub failed'
    }
    $likeness = Invoke-Tool 'workbench_review_likeness' @{
        reference = 'reference.png'; draft = 'reference.png'; regions = @{ ink = @(5, 2, 43, 31) }
    }
    if ($likeness.regions.ink.color.delta_e00_p95 -ne 0 -or !(Test-Path -LiteralPath $likeness.evidence)) {
        throw 'The bundled likeness worker could not compare aligned paintings'
    }
    $motion = Invoke-Tool 'workbench_review_motion' @{
        neutral = 'motion.png'; poses = @{ hold = 'motion.png'; seam = 'motion-seam.png' }
        regions = @{ body = @(9, 9, 39, 23) }; margin_px = 3
    }
    if ($motion.frames.hold.whole.thinned_px -ne 0 -or $motion.frames.hold.whole.protected_px -lt 1 -or
        $motion.frames.seam.regions.body.new_dark_stroke_px -lt 1 -or !(Test-Path -LiteralPath $motion.evidence)) {
        throw 'The bundled motion worker could not review transparent captures'
    }
    if ($InochiModel) {
        '{"fps":30,"frames":[{"pose":{}},{"pose":{}},{"pose":{}}]}' | Set-Content (Join-Path $Workspace 'strip.json') -Encoding utf8NoBOM
        $strip = Invoke-Tool 'workbench_render_inochi' @{artifact='model.inp';timeline='strip.json';strip_frame=2;width=240;height=300;crop=@(20,30,180,240)}
        if ($strip.frames.Count -ne 3 -or $strip.focus -ne 2 -or !(Test-Path -LiteralPath $strip.sheet)) { throw 'MCP motion strip failed' }
        $audit = Invoke-Tool 'workbench_audit_inochi_rig' @{ artifact = 'model.inp' }
        $digest = (Get-FileHash (Join-Path $Workspace 'model.inp') -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($audit.model_sha256 -ne $digest -or $audit.parts -lt 1) { throw 'Rig audit readback failed' }
        @{model_sha256=$digest; feed=@{samples=1}; dropped=@{renderSkippedFrames=1;outputSkippedFrames=0}} | ConvertTo-Json | Set-Content (Join-Path $Workspace 'capture.json') -Encoding utf8NoBOM
        $capture = Invoke-Tool 'workbench_check_inochi_capture' @{ artifact='model.inp'; receipt='capture.json' }
        if ($capture.consistent -or $capture.issues -notcontains 'renderSkippedFrames=1') { throw 'Capture skip not detected' }
        $info = Invoke-Tool 'workbench_inspect_inochi' @{artifact='model.inp';include_nodes=$true}
        if ($info.model_sha256 -ne $digest) { throw 'INP inspection digest mismatch' }
        $part = $info.nodes | Where-Object type -eq Part | Select-Object -First 1
        if (!$part) { throw 'INP contains no drawable part' }
        $changed = Invoke-Tool 'workbench_edit_inochi' @{artifact='model.inp';model_sha256=$digest;changes=@(@{node=$part.uuid;field='opacity';value=0.2})}
        if (!(Test-Path -LiteralPath $changed.file) -or $changed.model_sha256 -eq $digest -or !(Test-Path -LiteralPath $changed.audit)) { throw 'Edit candidate or audit is missing' }
        $preview = Invoke-Tool 'workbench_render_inochi' @{artifact='model.inp';compare=$changed.file;width=256;height=384}
        if ($preview.width -ne 512 -or $preview.compare_sha256 -ne $changed.model_sha256 -or !(Test-Path -LiteralPath $preview.first_frame)) { throw 'SDK comparison preview failed' }
        $match = Invoke-Tool 'workbench_check_inochi_capture' @{artifact='model.inp';receipt=$preview.receipt}
        if (!$match.consistent) { throw 'Offline render receipt failed verification' }
        $verification = Invoke-Tool 'workbench_verify_inochi' @{ artifact = 'model.inp' }
        if (!$verification.ok) { throw 'The bundled toolkit could not verify the test INP model' }
    }
    "Pure-Go MCP registered $($tools.Count) tools with zero Python runtime."
} finally {
    $server.StandardInput.Close()
    if (!$server.WaitForExit(5000)) { $server.Kill($true); $server.WaitForExit() }
    if ($server.ExitCode -ne 0) { Write-Warning ($serverErrors.GetAwaiter().GetResult()) }
    $server.Dispose()
}
