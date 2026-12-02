// Command live routes loopback VMC and sends continuously solved fabric to Inochi Session.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"os/signal"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("use rig, inspect or run")
	}
	var err error
	switch os.Args[1] {
	case "rig":
		flags := flag.NewFlagSet("rig", flag.ExitOnError)
		source := flags.String("rig", "", "base rig JSON")
		part := flags.String("part", "", "motion part ID for the original ribbon preset")
		configPath := flags.String("config", "", "cloth configuration JSON")
		out := flags.String("out", "", "new rig JSON")
		flags.Parse(os.Args[2:])
		if *source == "" || (*part == "" && *configPath == "") || *out == "" {
			log.Fatal("provide -rig, -out and either -part or -config")
		}
		config := defaultRecipe(131, 233)
		config.PartID = *part
		pieces := singlePiece(config)
		if *configPath != "" {
			pieces, err = loadPieces(*configPath)
			if err != nil {
				log.Fatal(err)
			}
			if *part != "" && (len(pieces) != 1 || *part != pieces[0].PartID) {
				log.Fatal("-part does not match the configuration")
			}
		}
		err = writeRig(*source, *out, pieces)
	case "inspect":
		flags := flag.NewFlagSet("inspect", flag.ExitOnError)
		configPath := flags.String("config", "", "cloth configuration JSON")
		flags.Parse(os.Args[2:])
		if *configPath == "" || flags.NArg() != 0 {
			log.Fatal("provide -config")
		}
		pieces, loadErr := loadPieces(*configPath)
		if loadErr != nil {
			log.Fatal(loadErr)
		}
		err = json.NewEncoder(os.Stdout).Encode(describePieces(pieces))
	case "run":
		flags := flag.NewFlagSet("run", flag.ExitOnError)
		input := flags.Int("input-port", 39550, "loopback VMC input port")
		output := flags.Int("session-port", 39549, "loopback Session VMC port")
		width := flags.Float64("width", 131, "ribbon texture width in original pixels")
		height := flags.Float64("height", 233, "ribbon texture height in original pixels")
		configPath := flags.String("config", "", "cloth configuration JSON")
		logPath := flags.String("measurements", "", "new JSONL file for frame measurements")
		contact := flags.Bool("contact", true, "enable the authoring capsule beside the ribbon")
		frameLimit := flags.Int("frames", 0, "stop after this many frames (0 runs until interrupted)")
		unbundled := flags.Bool("unbundled", false, "send individual OSC messages")
		flags.Parse(os.Args[2:])
		pieces := singlePiece(defaultRecipe(*width, *height))
		if *configPath != "" {
			flags.Visit(func(f *flag.Flag) {
				if f.Name == "width" || f.Name == "height" {
					log.Fatal("set texture dimensions in -config")
				}
			})
			pieces, err = loadPieces(*configPath)
			if err != nil {
				log.Fatal(err)
			}
		}
		if !*contact {
			for i := range pieces {
				pieces[i].Collider = nil
			}
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		err = run(ctx, *input, *output, pieces, *unbundled, *frameLimit, *logPath)
	default:
		err = fmt.Errorf("use rig, inspect or run")
	}
	if err != nil {
		log.Fatal(err)
	}
}

type measurement struct {
	Frame      int                `json:"frame"`
	Elapsed    float64            `json:"elapsed_seconds"`
	Roll       float64            `json:"roll_deg"`
	Wind       float64            `json:"wind"`
	TipX       float64            `json:"tip_x_px"`
	Contacts   int                `json:"contact_projections"`
	MaxOffset  float64            `json:"max_offset_px"`
	Clipped    int                `json:"clipped_signals"`
	SolveMsec  float64            `json:"solve_ms"`
	MissedTick bool               `json:"missed_tick"`
	Pieces     []pieceMeasurement `json:"pieces,omitempty"`
}

type pieceMeasurement struct {
	PartID      string  `json:"part_id"`
	AnchorRoll  float64 `json:"anchor_roll_deg"`
	TipX        float64 `json:"tip_x_px"`
	ProbeVertex int     `json:"probe_vertex,omitempty"`
	Contacts    int     `json:"contact_projections"`
	MaxOffset   float64 `json:"max_offset_px"`
	Clipped     int     `json:"clipped_signals"`
}

type liveCloth struct {
	piece   clothPiece
	anchor  *clothAnchor
	mesh    *ribbon
	active  []int
	probe   int
	signals [][]byte
	pending [][]byte
	packet  []byte
	sent    []float64
	refresh time.Time
}

func newLiveCloth(piece clothPiece) (liveCloth, error) {
	mesh, err := newRibbon(piece.recipe)
	if err != nil {
		return liveCloth{}, err
	}
	vertices := piece.movableVertices()
	tip := piece.vertexCount() - piece.Columns + piece.Columns/2
	state := liveCloth{piece: piece, mesh: mesh, active: vertices, probe: tip,
		signals: make([][]byte, 0, 2*len(vertices))}
	best := piece.vertexCount() * piece.vertexCount()
	for _, i := range vertices {
		state.signals = append(state.signals, blendMessage(piece.channel(i, 0)), blendMessage(piece.channel(i, 1)))
		if piece.MovableRegions != nil {
			dx, dy := i%piece.Columns-tip%piece.Columns, i/piece.Columns-tip/piece.Columns
			if distance := dx*dx + dy*dy; distance < best {
				best, state.probe = distance, i
			}
		}
	}
	return state, nil
}

func (state liveCloth) step(roll, wind float64) pieceMeasurement {
	piece := state.piece
	result := pieceMeasurement{PartID: piece.PartID, AnchorRoll: roll, Contacts: state.mesh.step(roll, wind)}
	result.TipX = state.mesh.offset(state.probe).X
	if piece.MovableRegions != nil {
		result.ProbeVertex = state.probe
	}
	for j, vertex := range state.active {
		point := state.mesh.offset(vertex)
		for axis, value := range [2]float64{point.X, point.Y} {
			result.MaxOffset = max(result.MaxOffset, math.Abs(value))
			if math.Abs(value) > piece.MaxOffset {
				result.Clipped++
			}
			level := float32(.5 + min(piece.MaxOffset, max(-piece.MaxOffset, value))/(2*piece.MaxOffset))
			message := state.signals[2*j+axis]
			binary.BigEndian.PutUint32(message[len(message)-4:], math.Float32bits(level))
		}
	}
	return result
}

const pieceRefreshInterval = 500 * time.Millisecond
const keepaliveInterval = 32 * time.Millisecond
const pieceTransmitDeltaPx = .075

func (state *liveCloth) updatePacket(now time.Time) []byte {
	refresh := !now.Before(state.refresh)
	threshold := pieceTransmitDeltaPx / (2 * state.piece.MaxOffset)
	state.pending = state.pending[:0]
	for i, signal := range state.signals {
		value := readFloat(signal[len(signal)-4:])
		if refresh || math.Abs(value-state.sent[i]) >= threshold {
			state.pending = append(state.pending, signal)
			state.sent[i] = value
		}
	}
	if refresh {
		state.refresh = now.Add(pieceRefreshInterval)
	}
	if len(state.pending) == 0 {
		return nil
	}
	state.packet = appendBundle(state.packet[:0], state.pending)
	return state.packet
}

func run(ctx context.Context, input, output int, pieces []clothPiece, unbundled bool, limit int, logPath string) error {
	if input < 1024 || input > 65535 || output < 1024 || output > 65535 || input == output || limit < 0 {
		return fmt.Errorf("use distinct loopback ports from 1024 to 65535 and a nonnegative frame limit")
	}
	head := &clothAnchor{}
	anchors := map[string]*clothAnchor{headAnchorBone: head}
	states := make([]liveCloth, 0, len(pieces))
	for _, piece := range pieces {
		state, err := newLiveCloth(piece)
		if err != nil {
			return err
		}
		bone := piece.anchorBone()
		anchor := anchors[bone]
		if anchor == nil {
			anchor = &clothAnchor{}
			anchors[bone] = anchor
		}
		state.anchor = anchor
		if !unbundled {
			state.packet = appendBundle(nil, state.signals)
			state.pending = make([][]byte, 0, len(state.signals))
			state.sent = make([]float64, len(state.signals))
		}
		states = append(states, state)
	}
	var report *json.Encoder
	if logPath != "" {
		file, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		defer file.Close()
		report = json.NewEncoder(file)
	}
	local := net.IPv4(127, 0, 0, 1)
	in, err := net.ListenUDP("udp4", &net.UDPAddr{IP: local, Port: input})
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: local, Port: output})
	if err != nil {
		return err
	}
	defer out.Close()
	fmt.Printf("VMC 127.0.0.1:%d → Inochi Session 127.0.0.1:%d\n", input, output)

	var airflow clothInput
	var wind float64
	handle := func(address, tags string, data []byte) {
		switch {
		case address == "/VMC/Ext/Bone/Pos" && tags == ",sfffffff":
			bone, pose := stringField(data)
			if anchor := anchors[bone]; anchor != nil {
				if value, ok := rollDegrees(pose); ok {
					anchor.input.receive(min(25, max(-25, value)), time.Now())
				}
			}
		case address == "/VMC/Ext/Blend/Val" && tags == ",sf":
			name, fields := stringField(data)
			if name == windSignal && len(fields) == 4 {
				if value := readFloat(fields); finite(value) {
					airflow.receive(min(1, max(-1, value)), time.Now())
				}
			}
		}
	}
	const framesPerSecond = 60
	const period = time.Second / framesPerSecond
	start := time.Now()
	lastOutput := start
	next := start.Add(period)
	buf := make([]byte, 65536)
	for frame := 0; (limit == 0 || frame < limit) && ctx.Err() == nil; frame++ {
		if err := in.SetReadDeadline(next); err != nil {
			return err
		}
		for time.Now().Before(next) {
			n, _, err := in.ReadFromUDP(buf)
			if errors.Is(err, os.ErrDeadlineExceeded) {
				break
			}
			if err != nil {
				return err
			}
			visit(buf[:n], 0, handle)
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			lastOutput = time.Now()
		}
		solveStart := time.Now()
		for _, anchor := range anchors {
			anchor.roll = advanceClothRoll(anchor.roll, anchor.input.at(solveStart))
		}
		wind = approach(wind, airflow.at(solveStart), 5.0/framesPerSecond)
		result := measurement{Frame: frame, Elapsed: solveStart.Sub(start).Seconds(), Roll: head.roll, Wind: wind}
		for i, state := range states {
			part := state.step(state.anchor.roll, wind)
			if i == 0 {
				result.TipX = part.TipX
			}
			result.Contacts += part.Contacts
			result.MaxOffset = max(result.MaxOffset, part.MaxOffset)
			result.Clipped += part.Clipped
			if len(states) > 1 || state.anchor != head {
				result.Pieces = append(result.Pieces, part)
			}
		}
		result.SolveMsec = float64(time.Since(solveStart)) / float64(time.Millisecond)
		for i := range states {
			state := &states[i]
			if unbundled {
				for _, message := range state.signals {
					if _, err := out.Write(message); err != nil {
						return err
					}
				}
			} else if packet := state.updatePacket(solveStart); len(packet) > 0 {
				// Each piece sends its changed channels together and periodically
				// refreshes the complete pose in case a datagram was lost.
				if _, err := out.Write(packet); err != nil {
					return err
				}
				lastOutput = time.Now()
			}
		}
		if !unbundled && time.Since(lastOutput) >= keepaliveInterval {
			if _, err := out.Write([]byte(vmcKeepalive)); err != nil {
				return err
			}
			lastOutput = time.Now()
		}
		next = next.Add(period)
		if time.Now().After(next) {
			result.MissedTick = true
			next = time.Now().Add(period)
		}
		if report != nil {
			if err := report.Encode(result); err != nil {
				return err
			}
		}
	}
	return nil
}
