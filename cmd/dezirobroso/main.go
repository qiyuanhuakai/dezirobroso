package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigreview"
	"dezirobroso/internal/workspace"
)

const usage = `dezirobroso
  init [-plan FILE] DIRECTORY
  migrate PILOT_JSON DIRECTORY
  capabilities
  inochi-info MODEL.inp|PET.dzpet
  pet-import [-roles FILE] -out NEW.dzpet MODEL.inp|MODEL.inx
  inochi-sync (-node ID -source SVG_OR_PNG [-group ID -canvas-width N -crop JSON] -out NEW.inp | -to-project DIR [-mode merge|overwrite|replace_all] [-group ID] [-dry-run]) MODEL.inp
  sync-from-inp -inp MODEL.inp -project DIR [-mode merge|overwrite|replace_all] [-scale N] [-stage-zoom F] [-parts P1,P2] [-exclude P1,P2] [-hide-replaced L1,L2] [-auto-hide-parents] [-group ID [-create-group]] [-id-prefix PFX] [-rig-preset NAME] [-update-motion-parts auto|true|false] [-include-empty] [-dry-run] [-out-json FILE.json]
  vector-split -project DIR (-auto [-filter-groups G,...] [-filter-layers L,...] | -batch FILE.json | (-layer ID | -part ID) -mode capsule|strips|cutline|polygons|components|underpaint) [-clip-mode auto|mask|clip|boolean] [-commit] [-dry-run] [-out-json FILE.json]
  inochi-edit [-node ID | -recipe REQUEST -out NEW.inp] MODEL.inp
  inochi-render [-zoom N] [-fit] [-half] [-width N] [-height N] [-no-physics] [-pose JSON | -timeline FILE | -pet-demo NEW.json | -pet-idle NEW.json] [-compare FILE] -out NEW_DIR MODEL.inp|PET.dzpet
  inochi-render -strip FRAME [-crop "[x,y,width,height]"] -timeline FILE -out NEW.png MODEL.inp|PET.dzpet
  rig-audit [-sdk] [-timeline FILE] [-parity-before FILE.inp] [-combo-stress] [-contact-audit] [-contact-strip FILE.png] [-rom-audit] MODEL.inp|MODEL.inx|PET.dzpet
  transition-audit (-timeline FILE MODEL.inp | -frames DIR) [-crop x,y,w,h] [-out DIR]
  capture-check MODEL.inp|PET.dzpet RECEIPT.json [TIMELINE.json]
  observe [-rev ID] [-from ID] -scope layer:ID|shape:ID|mark:ID [-context PX] -out DIRECTORY PROJECT
  ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT
  variant (list|sheet|audit) [-rev ID] [-group GROUP] [-scale N] [-out PATH] PROJECT
  pick (-at X,Y | -points FILE) [-rev ID | -proposal FILE] [-mode full|lineart|base] [-scale N] [-limit N] [-include-occluded] DIRECTORY
  export -format png|ora|svg|psd|inp|dzpet|zip|aseprite|spine|godot [-profile PROFILE] [-rev ID | -proposal FILE] [-inochi-rig FILE] [-rig-preset NAME] [-allow-controller-loss] [-inochi-stage-zoom N] [-auto-normal] [-normal-profile dome|pillow|bevel|cylinder|flat|face_sdf] [-normal-strength F] [-normal-mode composite|per_layer] [-normal-face-mode flat|sdf_shadow|rim_only|dome] [-layer ID | -variant GROUP=NAME,... | -motion-part ID] [-scale N] [-timeout DURATION] -out FILE_OR_DIR PROJECT
  auto-rig (-psd FILE.psd (-out FILE.inp | -measure-only) | -project DIR_OR_PLAN [-rev ID] [-measure-only] [-tier standard|s|s_plus] [-out-rig FILE.json] [-apply]) [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]
  normal-map -project DIR_OR_PLAN [-rev ID] [-profile dome|pillow|bevel|cylinder|flat|face_sdf] [-mode composite|per_layer] [-face-mode flat|sdf_shadow|rim_only|dome] [-light-mode anime|rim_only|physical] [-radius N] [-strength F] [-double-shadow-guard F] [-silhouette-weight F] [-local-relief F] [-rim-strength F] [-variant GROUP=NAME,...] [-rig FILE.json] [-include-hidden] [-relight] [-cel-steps N] -out DIR_OR_PNG
  transfer-rig -old DIR_OR_PLAN [-old-rev ID] -new DIR_OR_PLAN [-new-rev ID] [-rig FILE.json] [-method hybrid|mvc|rbf] [-repair-folds=true] [-out-rig FILE.json] [-apply]
  mesh-opt -mode arap|bleed|auto-weights (-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-stretch F] [-out-rig FILE.json] [-apply] | -in PART.png -out BLEED.png [-margin N] [-dir-x F -dir-y F] [-cone F] [-expand=true] | -skel SKEL.json [-max-influences N] [-smooth-iters N] [-bone NAME] [-heatmap OUT.png] [-out-json FILE.json])
  pixel-compile -project DIR_OR_PLAN [-rev ID] -width N -height N -out DIR [-max-colors N] [-clean-outline=true] [-remove-orphans=true] [-auto-outline] [-dither F] [-aseprite=true] [-frames N] [-res-preset auto|32|64|128] [-temporal-stable] [-merge-dups] [-foot-layer NAME] [-apply-patches FILE.json]
  stroke-vfx -mode boil|growth|bake-boil -project DIR_OR_PLAN [-rev ID] [-frame N] [-amplitude F] [-freq F] [-hold N] [-cycle N] [-seed N] [-progress F] [-growth-mode sequential|parallel|cascade] [-ease linear|ease_out|ease_in_out] [-layers ID,...] [-parts ID,...] [-rig FILE.json] [-out FILE.png] [-out-rig FILE.json] [-apply]
  motion-fx -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-preset snappy|bouncy|heavy|anticipated|hair_soft] [-f F] [-zeta F] [-r F] [-delay F] [-gain F] [-fps F] [-anims a,b] [-out-rig FILE.json] [-apply]
  head-turn -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-max-yaw F] [-max-pitch F] [-max-roll F] [-cols N] [-rows N] [-include-roll] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
  cast-shadow -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-auto=true] [-blur N] [-opacity F] [-light-x F -light-y F] [-preview OUT.png] [-out-rig FILE.json] [-apply]
  prosody -wav IN.wav -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-anim NAME] [-mode auto|speech|music] [-fps F] [-expressiveness F] [-seed N] [-out-rig FILE.json] [-apply]
  retarget [-list-presets] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] (-preset NAME | -ir FILE.json) [-out-rig FILE.json] [-apply]]
  collision-check -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-clamp] [-radius F] [-swing-deg F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
  turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]
  side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]
  correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]
  adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]
  rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]
  render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]
  ribbon-mesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-segments N] [-cols N] [-tip-bias F] [-root auto|top|bottom|left|right|anchor] [-skeleton] [-bones N] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
  physics-preset [-list] [-project DIR_OR_PLAN [-rev ID] [-rig FILE.json] -preset NAME [-parts ID,...] [-stages N] [-detune F] [-disable-detune] [-gravity-scale F] [-frequency-scale F] [-damping-scale F] [-gain-scale F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]]
  wind-tunnel -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-impulse head_flick_stop|jump_land|gust_pulse|steady_breeze] [-duration F] [-fps F] [-amplitude F] [-preset NAME] [-roles LAYER=ROLE,...] [-out-sheet FILE.png] [-out-json FILE.json]
  fold-shading -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-parts ID,...] [-shadow-map PART=SHADOW,...] [-highlight-map PART=HL,...] [-shadow-base F] [-shadow-max F] [-highlight-blend Screen|AddGlow] [-slide-gain F] [-max-slide F] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-apply]
  hand-rig -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]
  vbridger-mouth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]
  jelly-eye -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]
  joint-cap (-in PART.png | -project DIR_OR_PLAN [-rev ID] -part ID [-commit] [-keep-source-visible] [-group ID]) [-kind elbow|knee|wrist|shoulder|finger] [-cx F -cy F] [-radius F] [-overlap F] [-bleed N] [-crease=true] [-out-dir DIR]
  outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp [-compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]] | -merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]
  tier-audit (-inp FILE.inp | -project DIR_OR_PLAN [-rev ID] [-rig FILE.json]) [-out-json FILE.json] [-out-md FILE.md]
  split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]
  combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]
  rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]
  corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]
  part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID] [-commit] [-replace-source] [-group ID]) [-expand N] [-no-exclude-dark] [-out FILE.png] [-out-overlay FILE.png]
  grip-kit [-inp IN.inp] [-out-inp OUT.inp] [-side left|right|both] [-param NAME] [-prop NAME] [-grasp auto|KIND] [-palm-facing F] [-prop-facing F] [-topology] [-prop-rig-blueprint] [-inject-prop-rig] [-list-grasps] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-slice-painted FILE [-slice-mode gamepad_back|mic_front|sword_thumb_front] [-slice-out-dir DIR] [-slice-board FILE.png] [-project DIR -commit [-prefix PFX] [-canvas-rect X,Y,W,H | -anchor-part ID] [-group ID] [-alternate=true]]] [-out-json FILE.json]
  hand-synth -preset gamepad_play|mic_hold|sword_hold [-side left|right|both] [-width N] [-height N] [-prop-png FILE] [-palette-png FILE] [-out-dir DIR] [-out-composite FILE.png] [-before-png FILE.png] [-out-board FILE.png] [-title TEXT]
  fullbody-ik -skel SKEL.json [-req REQ.json | -crouch-reach X,Y] [-fps 30] [-out-json FILE.json] [-out-clip FILE.json]
  sleeve-solve -inp IN.inp -param NAME -sleeve NODE -arm-root NODE -elbow NODE -wrist NODE [-cuff-reverse NODE] [-fold NODE -hide-fold] [-cuff-rest X,Y] [-slide-back 82] [-ruffle-scale 0.65] [-inward-compress 0.40] [-gravity-sag 18] [-out-inp OUT.inp] [-out-json REPORT.json]
  prop-ik -inp IN.inp -prop NODE [-mode dual_arm|one_hand] [-preset gamepad_play|sword_flourish|mic_sway|cup_sip|two_hand_slash | -traj FILE.json] [-param NAME] [-grip-l X,Y] [-grip-r X,Y] [-amp F] [-out-inp OUT.inp] [-out-json FILE.json]
  leg-ik -inp IN.inp [-mode crouch|jump|both] [-drop F] [-jump-height F] [-max-bow F] [-crouch-param NAME] [-jump-param NAME] [-shadow-node NAME] [-out-inp OUT.inp] [-out-json FILE.json]
  plan -request FILE [-timeout DURATION] DIRECTORY
  preview -request FILE [-timeout DURATION] -out CANDIDATE_DIR DIRECTORY
  commit -proposal FILE [-timeout DURATION] DIRECTORY
  restore -request FILE DIRECTORY
  plan [-rev ID] PROJECT
  render [-rev ID] [-mode full|layout|lineart|base] [-layer ID] [-scale N] PROJECT PNG
  ora-layers FILE.ora
  ora-split -layer ID (-rect L,T,R,B | -mask FILE.png | -polygon POINTS.json) [-name NAME] -out NEW.ora FILE.ora
  pixel-animation -format aseprite|spritesheet|mp4 [-action NAME | -all-frames | -frames FIRST:LAST] [-timings JSON] -out FILE INPUT
  pixel-sequence -recipe JSON -out FILE INPUT
  pixel-frame-diff -reference FRAME -current FRAME -out FILE INPUT
  pixel-review -rule RULE.json INPUT
  pixel-frame-project -frame FRAME [-cell-size N] -out DIRECTORY INPUT
  pixel-frame-copy -frame FRAME -project DIRECTORY [-rev ID] -out FILE INPUT
  painting-timeline generate [-mode composed|revision|history] [-rev ID | -from ID -to ID] [-duration DURATION] [-hold-final DURATION] [-overlap F] [-guides] [-include-variants] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-layer-panel] [-layer-panel-width PX] [-layer-panel-theme auto|light|dark] [-layer-panel-title TEXT] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-reassemble] [-explode-frames] [-explode-max-layers N] [-out FILE] [-cues-out FILE] [-overwrite] PROJECT|MODEL.inp
  painting-timeline history [-raw] [-from ID] [-to ID] [-duration DURATION] [-guides] [-include-variants] [-layer ID,...] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-max-layers N] [-out FILE] [-overwrite] PROJECT
  painting-replay [-mode composed|revision|history | -timeline FILE] [-rev ID | -from ID -to ID] [-layer ID,...] [-guides] [-include-variants] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-layer-panel] [-layer-panel-width PX] [-layer-panel-theme auto|light|dark] [-layer-panel-title TEXT] [-duration DURATION] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-reassemble] [-explode-frames] [-explode-max-layers N] [-fps N] [-resolution SPEC] [-scale N] [-matte '#RRGGBB'] [-crf N] [-hw-encode auto|on|off] [-gpu auto|on|off] [-music FILE] [-music-gain F] [-at DURATION | -progress T] [-overwrite] -out FILE PROJECT|MODEL.inp
  painting-soundtrack synth -timeline FILE -out FILE.wav [-style ambient|sketch|foley] [-key NOTE] [-minor] [-seed N] [-gain F] [-brush] [-brush-gain F] [-tempo F] [-sample-rate N] [-overwrite]
  painting-soundtrack mix -bgm FILE -overlay FILE -out FILE [-bgm-gain F] [-overlay-gain F] [-bgm-offset DURATION] [-bgm-loop] [-duck F] [-duration DURATION] [-fade-in DURATION] [-fade-out DURATION] [-normalize] [-target-lufs F] [-sample-rate N] [-overwrite]
  painting-soundtrack mux -video FILE -audio FILE -out FILE.mp4 [-gain F] [-fade-in DURATION] [-fade-out DURATION] [-overwrite]
  diff -from ID [-to ID] PROJECT PNG
  inspect [-rev ID] [-scope workflow|geometry|motion|motion-bounds|motion-coverage|value|silhouette|palette] [-scale N] [-from ID] [-out PNG] [-dual-bg-out PNG] [-layers ID,...] [-max-swatches N] PROJECT
  fork [-rev ID] SOURCE DESTINATION
  update [-check] [-release LATEST|vX.Y.Z|URL] [-dir INSTALL_DIR] [-out DIR] [-apply] [-restart]`

type readOptions struct {
	revision, from, mode, layer, out, scope string
	inspectOut, dualBgOut, layersCSV        string
	scale, maxSwatches                      int
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errPixelReviewFindings) {
			os.Exit(1) // The full, machine-readable findings are already on stdout.
		}
		if workspaceCommand(os.Args[1:]) {
			printWorkspaceError(err)
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "update":
		return runUpdate(args[1:])
	case "auto-rig":
		return runAutoRig(args[1:])
	case "normal-map":
		return runNormalMap(args[1:])
	case "transfer-rig":
		return runTransferRig(args[1:])
	case "pixel-compile":
		return runPixelCompile(args[1:])
	case "mesh-opt":
		return runMeshOpt(args[1:])
	case "stroke-vfx":
		return runStrokeVFX(args[1:])
	case "motion-fx":
		return runMotionFX(args[1:])
	case "head-turn":
		return runHeadTurn(args[1:])
	case "cast-shadow":
		return runCastShadow(args[1:])
	case "prosody":
		return runProsody(args[1:])
	case "retarget":
		return runRetarget(args[1:])
	case "collision-check":
		return runCollisionCheck(args[1:])
	case "turnaround-compile":
		return runTurnaroundCompile(args[1:])
	case "side-guide":
		return runSideGuide(args[1:])
	case "correspondent-mesh":
		return runCorrespondentMesh(args[1:])
	case "adaptive-remesh":
		return runAdaptiveRemesh(args[1:])
	case "rig-doctor":
		return runRigDoctor(args[1:])
	case "render-postfx":
		return runRenderPostFX(args[1:])
	case "ribbon-mesh":
		return runRibbonMesh(args[1:])
	case "physics-preset":
		return runPhysicsPreset(args[1:])
	case "wind-tunnel":
		return runWindTunnel(args[1:])
	case "fold-shading":
		return runFoldShading(args[1:])
	case "hand-rig":
		return runHandRig(args[1:])
	case "vbridger-mouth":
		return runVBridgerMouth(args[1:])
	case "jelly-eye":
		return runJellyEye(args[1:])
	case "joint-cap":
		return runJointCap(args[1:])
	case "outfit-packer":
		return runOutfitPacker(args[1:])
	case "tier-audit":
		return runTierAudit(args[1:])
	case "split-parity":
		return runSplitParity(args[1:])
	case "combo-stress":
		return runComboStress(args[1:])
	case "rig-mirror":
		return runRigMirror(args[1:])
	case "corner-synth":
		return runCornerSynth(args[1:])
	case "part-inpaint":
		return runPartInpaint(args[1:])
	case "grip-kit":
		return runGripKit(args[1:])
	case "prop-ik":
		return runPropIK(args[1:])
	case "leg-ik":
		return runLegIK(args[1:])
	case "hand-synth":
		return runHandSynth(args[1:])
	case "fullbody-ik":
		return runFullBodyIK(args[1:])
	case "sleeve-solve":
		return runSleeveSolve(args[1:])
	case "pet-import":
		return runPetImport(args[1:])
	case "inochi-edit":
		return runRigEdit(args[1:])
	case "inochi-sync":
		return runInochiSync(args[1:])
	case "sync-from-inp":
		return runSyncFromINP(args[1:])
	case "vector-split":
		return runVectorSplit(args[1:])
	case "inochi-render":
		return runInochi(args[1:])
	case "inochi-info":
		if len(args) != 2 {
			return errors.New("usage: inochi-info MODEL.inp")
		}
		model, err := petpack.Load(args[1])
		if err != nil {
			return err
		}
		return printJSON(model)
	case "rig-audit":
		flags := flag.NewFlagSet("rig-audit", flag.ContinueOnError)
		sdk := flags.Bool("sdk", false, "sample actual SDK mesh deformation with physics, requires -timeline")
		take := flags.String("timeline", "", "check combined mesh offsets at each recorded frame")
		parityBefore := flags.String("parity-before", "", "optional baseline .inp file to compute split_parity against")
		comboStress := flags.Bool("combo-stress", false, "run multi-axis extreme corner combination stress audit")
		contactAudit := flags.Bool("contact-audit", false, "run joint contact seam audit")
		contactStrip := flags.String("contact-strip", "", "write 4x zoom contact seam strip PNG (implies -contact-audit)")
		romAudit := flags.Bool("rom-audit", false, "run anatomical range-of-motion audit")
		propPenetration := flags.Bool("prop-penetration", false, "run hand-prop chirality, occlusion and penetration audit")
		propNode := flags.String("prop-node", "", "target prop node for -prop-penetration")
		propFacing := flags.String("prop-facing", "", "prop facing for -prop-penetration: default|screen_facing_user|display_to_camera")
		palmFacing := flags.String("palm-facing", "", "palm facing for -prop-penetration: toward_self|toward_camera|inward_medial|downward")
		penetrationMap := flags.String("penetration-map", "", "write 512x512 hand-prop penetration diagnostic PNG (implies -prop-penetration)")
		handScale := flags.Bool("hand-scale", false, "run true alpha-pixel hand scale parity audit")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || *sdk && *take == "" {
			return errors.New("usage: rig-audit [-sdk -timeline FILE] [-parity-before FILE.inp] [-combo-stress] [-contact-audit] [-contact-strip FILE.png] [-rom-audit] [-prop-penetration] [-prop-node NODE] [-prop-facing F] [-palm-facing F] [-penetration-map FILE.png] [-hand-scale] MODEL.inp|MODEL.inx|PET.dzpet")
		}
		var baseReport any
		if *take != "" {
			m, err := petpack.Load(flags.Arg(0))
			if err != nil {
				return err
			}
			t, err := inochi.ReadTimeline(*take)
			if err != nil {
				return err
			}
			if *sdk {
				report, err := m.AuditSDK(context.Background(), t)
				if err != nil {
					return err
				}
				baseReport = report
			} else {
				combined, err := m.AuditPoses(t)
				if err != nil {
					return err
				}
				baseReport = combined
			}
		} else {
			report, err := petpack.Audit(flags.Arg(0))
			if err != nil {
				return err
			}
			baseReport = report
		}
		wantContact := *contactAudit || strings.TrimSpace(*contactStrip) != ""
		wantPropPen := *propPenetration || strings.TrimSpace(*penetrationMap) != ""
		if strings.TrimSpace(*parityBefore) == "" && !*comboStress && !wantContact && !*romAudit && !wantPropPen && !*handScale {
			return printJSON(baseReport)
		}
		outMap, err := marshalReportToMap(baseReport)
		if err != nil {
			return err
		}
		if strings.TrimSpace(*parityBefore) != "" {
			sp, err := rigreview.AuditSplitParity(*parityBefore, flags.Arg(0), rigreview.SplitParityOptions{})
			if err != nil {
				return err
			}
			outMap["split_parity"] = sp
		}
		if *comboStress {
			cs, err := rigreview.AuditComboStress(flags.Arg(0), rigreview.ComboStressOptions{})
			if err != nil {
				return err
			}
			outMap["combo_stress"] = cs
		}
		if wantContact {
			ca, err := rigreview.AuditContactSeams(flags.Arg(0), rigreview.DefaultContactOptions())
			if err != nil {
				return err
			}
			outMap["contact_audit"] = ca
			if strings.TrimSpace(*contactStrip) != "" {
				if err := rigreview.RenderContactZoomStrip(flags.Arg(0), &ca, *contactStrip, rigreview.DefaultContactOptions()); err != nil {
					return err
				}
				outMap["contact_strip"] = *contactStrip
			}
		}
		if *romAudit {
			ra, err := rigreview.AuditAnatomicalROM(flags.Arg(0), rigreview.DefaultROMOptions())
			if err != nil {
				return err
			}
			outMap["rom_audit"] = ra
		}
		if wantPropPen {
			pOpts := rigreview.DefaultPropPenetrationOptions()
			pOpts.PropNode = *propNode
			if pf, ok := gripkit.NormalizePropFacing(*propFacing); !ok {
				return fmt.Errorf("E_SCHEMA: invalid -prop-facing %q", *propFacing)
			} else {
				pOpts.PropFacing = pf
			}
			if pm, ok := gripkit.NormalizePalmFacing(*palmFacing); !ok {
				return fmt.Errorf("E_SCHEMA: invalid -palm-facing %q", *palmFacing)
			} else {
				pOpts.PalmFacing = pm
			}
			pp, err := rigreview.AuditHandPropPenetration(flags.Arg(0), pOpts)
			if err != nil {
				return err
			}
			outMap["prop_penetration_audit"] = pp
			if strings.TrimSpace(*penetrationMap) != "" {
				if err := rigreview.RenderPropPenetrationMap(flags.Arg(0), pp, *penetrationMap, pOpts); err != nil {
					return err
				}
				outMap["penetration_map"] = *penetrationMap
			}
		}
		if *handScale {
			hs, err := rigreview.AuditHandScaleParity(flags.Arg(0), rigreview.DefaultHandScaleOptions())
			if err != nil {
				return err
			}
			outMap["hand_scale_audit"] = hs
		}
		return printJSON(outMap)
	case "ref-audit":
		flags := flag.NewFlagSet("ref-audit", flag.ContinueOnError)
		refPath := flags.String("ref", "", "reference PNG path")
		rev := flags.String("rev", "", "revision (default current)")
		layersCSV := flags.String("layers", "", "comma-separated layer IDs (default all)")
		outDir := flags.String("out", "", "optional output directory for ref-audit.json and ref-audit-board.png")
		propose := flags.String("propose", "", "optional output path for occlusion-safe plan request JSON")
		maxDelta := flags.Float64("max-delta", 18.0, "max per-channel RGB shift for proposed color calibrations")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("usage: ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT")
		}
		var layers []string
		if strings.TrimSpace(*layersCSV) != "" {
			for _, id := range strings.Split(*layersCSV, ",") {
				if id = strings.TrimSpace(id); id != "" {
					layers = append(layers, id)
				}
			}
		}
		report, err := workspace.RunRefAudit(context.Background(), flags.Arg(0), workspace.RefAuditOptions{
			ReferencePath: *refPath,
			Revision:      *rev,
			Layers:        layers,
			OutDir:        *outDir,
			ProposePath:   *propose,
			MaxDelta:      *maxDelta,
		})
		if err != nil {
			return err
		}
		return printJSON(report)
	case "transition-audit":
		return runTransitionAudit(args[1:])
	case "variant":
		return runVariant(args[1:])
	case "capture-check":
		if len(args) != 3 && len(args) != 4 {
			return errors.New("usage: capture-check MODEL.inp RECEIPT.json [TIMELINE.json]")
		}
		timeline := ""
		if len(args) == 4 {
			timeline = args[3]
		}
		report, err := petpack.CheckCapture(args[1], args[2], timeline)
		if err != nil {
			return err
		}
		return printJSON(report)
	}
	if workspaceCommand(args) {
		return runWorkspace(args)
	}
	command := flag.NewFlagSet(args[0], flag.ContinueOnError)
	command.Usage = func() { fmt.Fprintln(command.Output(), usage) }
	var options readOptions
	argc := 2
	switch args[0] {
	case "render":
		command.StringVar(&options.revision, "rev", "", "revision (default current)")
		command.StringVar(&options.mode, "mode", "full", "full, layout, lineart or base")
		command.StringVar(&options.layer, "layer", "", "drawing layer (default all)")
		command.IntVar(&options.scale, "scale", 1, "rerasterize at an integer multiple of the canvas")
	case "diff":
		command.StringVar(&options.from, "from", "", "baseline revision")
		command.StringVar(&options.revision, "to", "", "comparison revision (default current)")
	case "inspect", "plan":
		argc = 1
		command.StringVar(&options.revision, "rev", "", "revision (default current)")
		if args[0] == "inspect" {
			command.StringVar(&options.scope, "scope", "", "inspect workflow, geometry, motion, motion-bounds, motion-coverage, value, silhouette or palette")
			command.StringVar(&options.from, "from", "", "baseline revision for workflow impact")
			command.IntVar(&options.scale, "scale", 1, "raster scale for -scope motion-bounds (1..4)")
			command.StringVar(&options.inspectOut, "out", "", "optional PNG output path for -scope value, -scope silhouette or -scope palette")
			command.StringVar(&options.dualBgOut, "dual-bg-out", "", "optional side-by-side black/white background comparison PNG path for -scope silhouette")
			command.StringVar(&options.layersCSV, "layers", "", "optional comma-separated layer IDs for -scope silhouette")
			command.IntVar(&options.maxSwatches, "max-swatches", 6, "maximum dominant OKLab palette swatches for -scope palette (2..12)")
		}
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
	if err := command.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if command.NArg() != argc {
		return errors.New(usage)
	}
	in, out := command.Arg(0), command.Arg(1)
	options.out = out
	if options.scope != "" && options.scope != "workflow" && options.scope != "geometry" && options.scope != "motion" && options.scope != "motion-bounds" && options.scope != "motion-coverage" && options.scope != "value" && options.scope != "silhouette" && options.scope != "palette" {
		return fmt.Errorf("unsupported inspection scope %q", options.scope)
	}
	if command.Name() == "diff" && options.from == "" {
		return errors.New("diff requires -from ID")
	}
	if command.Name() == "inspect" && options.from != "" && options.scope != "workflow" {
		return errors.New("inspect -from requires -scope workflow")
	}
	info, err := os.Stat(in)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return runDirectoryRead(command.Name(), workspace.Store{Dir: in}, options)
	}
	p, err := pilot.Load(in)
	if err != nil {
		return err
	}
	return runLegacyRead(command.Name(), p, options)
}

func runDirectoryRead(name string, store workspace.Store, options readOptions) error {
	ids := []string{options.revision}
	if options.from != "" {
		ids = append(ids, options.from)
	}
	head, snapshots, err := store.ReadSnapshots(context.Background(), ids...)
	if err != nil {
		return err
	}
	selected := snapshots[0]
	if name == "diff" {
		return writeDiff(snapshots[1].Revision, selected.Revision, options.out)
	}
	if options.from != "" {
		baseline := snapshots[1]
		return compareWorkflow(baseline.Revision, selected.Revision, &head, &selected, &baseline.Ref)
	}
	return runReadCommand(name, selected.Revision, options, &head, &selected)
}

func runLegacyRead(name string, p pilot.Project, options readOptions) error {
	rev, err := p.Find(options.revision)
	if err != nil {
		return err
	}
	if name == "diff" {
		before, err := p.Find(options.from)
		if err != nil {
			return err
		}
		return writeDiff(before, rev, options.out)
	}
	if options.from != "" {
		before, err := p.Find(options.from)
		if err != nil {
			return err
		}
		return compareWorkflow(before, rev, nil, nil, nil)
	}
	return runReadCommand(name, rev, options, nil, nil)
}

func runReadCommand(name string, rev pilot.Revision, options readOptions, head *workspace.Head, snapshot *workspace.Snapshot) error {
	switch name {
	case "plan":
		return printJSON(rev.Plan())
	case "render":
		img, err := pilot.RenderAtScale(context.Background(), rev, options.mode, options.layer, options.scale)
		if err != nil {
			return err
		}
		return savePNG(options.out, img)
	case "inspect":
		if options.scope == "workflow" {
			return printWorkflow(rev, head, snapshot, nil, nil)
		}
		if options.scope == "geometry" {
			return printJSON(pilot.InspectGeometry(rev))
		}
		if options.scope == "motion" {
			return printMotionMapping(rev, head, snapshot)
		}
		if options.scope == "motion-bounds" {
			return printMotionBounds(context.Background(), rev, head, snapshot, options.scale)
		}
		if options.scope == "motion-coverage" {
			return printMotionCoverage(rev, head, snapshot)
		}
		if options.scope == "value" {
			return inspectValue(context.Background(), rev, head, snapshot, options.inspectOut)
		}
		if options.scope == "silhouette" {
			return inspectSilhouette(context.Background(), rev, head, snapshot, options.inspectOut, options.dualBgOut, options.layersCSV)
		}
		if options.scope == "palette" {
			return inspectPalette(context.Background(), rev, head, snapshot, options.inspectOut, options.maxSwatches)
		}
		type layerInfo struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Count         int    `json:"operation_count"`
			ReferenceOnly bool   `json:"reference_only,omitempty"`
		}
		type pressureInfo struct {
			ID          string  `json:"id"`
			LayerID     string  `json:"layer_id"`
			Brush       string  `json:"brush"`
			Sampling    string  `json:"sampling"`
			MaxWidth    float64 `json:"max_width_px"`
			SampleCount int     `json:"sample_count"`
			Editable    bool    `json:"editable"`
		}
		type hatchInfo struct {
			ID           string           `json:"id"`
			LayerID      string           `json:"layer_id"`
			Clip         string           `json:"clip"`
			Generator    string           `json:"generator"`
			Subdivisions int              `json:"subdivisions"`
			FrozenLines  int              `json:"frozen_line_count"`
			Editable     bool             `json:"editable"`
			Band         *pilot.HatchBand `json:"band,omitempty"`
		}
		type dryInfo struct {
			ID         string   `json:"id"`
			LayerID    string   `json:"layer_id"`
			Clip       string   `json:"clip,omitempty"`
			Generator  string   `json:"generator"`
			Seed       uint32   `json:"seed"`
			Epoch      uint32   `json:"random_epoch"`
			Grains     int      `json:"frozen_grain_count"`
			Editable   bool     `json:"editable"`
			FiberAngle *float64 `json:"fiber_angle_degrees,omitempty"`
		}
		status, reason := rev.Status()
		info := struct {
			ID              string              `json:"id"`
			Parent          string              `json:"parent,omitempty"`
			Project         *workspace.Head     `json:"project,omitempty"`
			Status          string              `json:"status"`
			StatusReason    string              `json:"status_reason,omitempty"`
			Brief           pilot.Brief         `json:"brief"`
			Canvas          [2]int              `json:"canvas"`
			FringeLength    int                 `json:"fringe_length,omitempty"`
			FringeWriteIDs  []string            `json:"fringe_write_ids,omitempty"`
			ShapeWriteIDs   map[string][]string `json:"shape_write_ids,omitempty"`
			PressureStrokes []pressureInfo      `json:"pressure_strokes,omitempty"`
			Hatches         []hatchInfo         `json:"hatches,omitempty"`
			DryBrushes      []dryInfo           `json:"dry_brushes,omitempty"`
			Layers          []layerInfo         `json:"layers"`
			Edit            *pilot.Edit         `json:"edit,omitempty"`
		}{
			ID: rev.ID, Parent: rev.Parent, Project: head, Status: status, StatusReason: reason, Brief: rev.Brief,
			Canvas: [2]int{rev.Width, rev.Height}, FringeLength: rev.Shapes[pilot.FringeShape].Length, Edit: rev.Edit,
		}
		frozenIndex := 0
		for _, item := range rev.Layers {
			info.Layers = append(info.Layers, layerInfo{item.ID, item.Name, len(item.Marks), item.ReferenceOnly})
			for _, mark := range item.Marks {
				if s := mark.Pressure; s != nil {
					info.PressureStrokes = append(info.PressureStrokes,
						pressureInfo{mark.ID, item.ID, s.Brush, s.Sampling, s.MaxWidth, len(s.Samples), s.Available() && mark.OverridePath == ""})
				}
				if h := mark.Hatch; h != nil {
					count := 0
					if frozenIndex < len(rev.Frozen) {
						count = len(rev.Frozen[frozenIndex].HatchSlots)
					}
					info.Hatches = append(info.Hatches, hatchInfo{mark.ID, item.ID, mark.Clip,
						h.Generator, h.Subdivisions, count, h.Available() && mark.OverridePath == "", h.Band})
				}
				if d := mark.Dry; d != nil {
					count := 0
					if frozenIndex < len(rev.Frozen) {
						count = len(rev.Frozen[frozenIndex].DryGrains)
					}
					info.DryBrushes = append(info.DryBrushes, dryInfo{mark.ID, item.ID, mark.Clip, d.Generator,
						d.Seed, d.Epoch, count, d.Available() && mark.OverridePath == "", d.FiberAngle})
				}
				frozenIndex++
			}
		}
		if rev.HasFringeBinding() {
			info.FringeWriteIDs = rev.FringeWriteIDs()
		}
		info.ShapeWriteIDs = rev.ShapeWriteIDs()
		return printJSON(info)
	}
	panic("unreachable command")
}

func inspectValue(ctx context.Context, rev pilot.Revision, head *workspace.Head, snapshot *workspace.Snapshot, outPath string) error {
	img, err := pilot.RenderDrawingAtScale(ctx, rev, "", 1)
	if err != nil {
		return err
	}
	rep := pilot.AnalyzeLuminance(img)
	var writtenPath string
	if outPath != "" {
		lumaImg := pilot.RenderLuminanceImage(img)
		if err := savePNG(outPath, lumaImg); err != nil {
			return err
		}
		writtenPath = outPath
	}
	type valueOutput struct {
		ProjectID  string                `json:"project_id,omitempty"`
		RevisionID string                `json:"revision_id"`
		Revision   *workspace.RevisionRef `json:"revision,omitempty"`
		pilot.LuminanceReport
		ImagePath string `json:"image_path,omitempty"`
	}
	out := valueOutput{
		RevisionID:      rev.ID,
		LuminanceReport: rep,
		ImagePath:       writtenPath,
	}
	if head != nil {
		out.ProjectID = head.ProjectID
	}
	if snapshot != nil {
		ref := snapshot.Ref
		out.Revision = &ref
	}
	return printJSON(out)
}

func inspectSilhouette(ctx context.Context, rev pilot.Revision, head *workspace.Head, snapshot *workspace.Snapshot, outPath, dualBgOut, layersCSV string) error {
	img, err := renderInspectLayers(ctx, rev, layersCSV)
	if err != nil {
		return err
	}
	rep := pilot.AnalyzeSilhouette(img)
	var writtenSil, writtenDual string
	if outPath != "" {
		silImg := pilot.RenderSilhouetteImage(img)
		if err := savePNG(outPath, silImg); err != nil {
			return err
		}
		writtenSil = outPath
	}
	if dualBgOut != "" {
		dualImg := pilot.RenderDualBackgroundComparison(img)
		if err := savePNG(dualBgOut, dualImg); err != nil {
			return err
		}
		writtenDual = dualBgOut
	}
	type silhouetteOutput struct {
		ProjectID  string                 `json:"project_id,omitempty"`
		RevisionID string                 `json:"revision_id"`
		Revision   *workspace.RevisionRef `json:"revision,omitempty"`
		pilot.SilhouetteReport
		ImagePath       string `json:"image_path,omitempty"`
		DualBgImagePath string `json:"dual_bg_image_path,omitempty"`
	}
	out := silhouetteOutput{
		RevisionID:       rev.ID,
		SilhouetteReport: rep,
		ImagePath:        writtenSil,
		DualBgImagePath:  writtenDual,
	}
	if head != nil {
		out.ProjectID = head.ProjectID
	}
	if snapshot != nil {
		ref := snapshot.Ref
		out.Revision = &ref
	}
	return printJSON(out)
}

func inspectPalette(ctx context.Context, rev pilot.Revision, head *workspace.Head, snapshot *workspace.Snapshot, outPath string, maxSwatches int) error {
	img, err := pilot.RenderDrawingAtScale(ctx, rev, "", 1)
	if err != nil {
		return err
	}
	rep := pilot.AnalyzePaletteHarmony(img, maxSwatches)
	var writtenPath string
	if outPath != "" {
		card := pilot.RenderPaletteCard(rep)
		if err := savePNG(outPath, card); err != nil {
			return err
		}
		writtenPath = outPath
	}
	type paletteOutput struct {
		ProjectID  string                 `json:"project_id,omitempty"`
		RevisionID string                 `json:"revision_id"`
		Revision   *workspace.RevisionRef `json:"revision,omitempty"`
		pilot.PaletteAuditReport
		ImagePath string `json:"image_path,omitempty"`
	}
	out := paletteOutput{
		RevisionID:         rev.ID,
		PaletteAuditReport: rep,
		ImagePath:          writtenPath,
	}
	if head != nil {
		out.ProjectID = head.ProjectID
	}
	if snapshot != nil {
		ref := snapshot.Ref
		out.Revision = &ref
	}
	return printJSON(out)
}

func renderInspectLayers(ctx context.Context, rev pilot.Revision, layersCSV string) (*image.NRGBA, error) {
	if strings.TrimSpace(layersCSV) == "" {
		return pilot.RenderDrawingAtScale(ctx, rev, "", 1)
	}
	want := make(map[string]bool)
	var ids []string
	for _, raw := range strings.Split(layersCSV, ",") {
		if id := strings.TrimSpace(raw); id != "" {
			if !want[id] {
				want[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return pilot.RenderDrawingAtScale(ctx, rev, "", 1)
	}
	known := make(map[string]bool, len(rev.Layers))
	for _, l := range rev.Layers {
		known[l.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return nil, fmt.Errorf("E_ID: drawing layer %q not found", id)
		}
	}
	if len(ids) == 1 {
		return pilot.RenderDrawingAtScale(ctx, rev, ids[0], 1)
	}
	filtered := rev
	filtered.Layers = make([]pilot.Layer, len(rev.Layers))
	for i, l := range rev.Layers {
		if want[l.ID] {
			l.Hidden = false
			l.ReferenceOnly = false
		} else {
			l.Hidden = true
		}
		filtered.Layers[i] = l
	}
	if len(rev.Groups) > 0 {
		filtered.Groups = make([]pilot.LayerGroup, len(rev.Groups))
		for i, g := range rev.Groups {
			g.Hidden = false
			filtered.Groups[i] = g
		}
	}
	return pilot.RenderDrawingAtScale(ctx, filtered, "", 1)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func savePNG(path string, img image.Image) error {
	var encoded bytes.Buffer
	if err := pilot.EncodePNG(&encoded, img); err != nil {
		return err
	}
	return saveOutput(path, encoded.Bytes())
}

func saveOutput(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	return errors.Join(writeErr, f.Close())
}

func writeDiff(before, after pilot.Revision, path string) error {
	first, err := pilot.Render(before, "full", "")
	if err != nil {
		return err
	}
	second, err := pilot.Render(after, "full", "")
	if err != nil {
		return err
	}
	diff, pixels := pilot.CompareImages(first, second)
	if err := savePNG(path, diff); err != nil {
		return err
	}
	return printJSON(struct {
		From string `json:"from"`
		To   string `json:"to"`
		pilot.PixelDiff
	}{before.ID, after.ID, pixels})
}
