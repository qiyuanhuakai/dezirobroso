package mcpserver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ServerName and ServerVersion match the MCP server metadata expected by clients.
const (
	ServerName    = "dezirobroso-workbench"
	ServerVersion = "0.4.65"
)

// ToolHandler executes a registered MCP tool with decoded JSON arguments and
// returns a structured JSON-serializable map.
type ToolHandler func(args map[string]any) (map[string]any, error)

// Tool describes one registered MCP tool.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Handler     ToolHandler    `json:"-"`
}

// Server is a pure-Go MCP JSON-RPC 2.0 server over stdio.
type Server struct {
	Workspace      *Workspace
	profile        string
	allOrder       []string
	allTools       map[string]Tool
	order          []string
	tools          map[string]Tool
	legacyHandlers map[string]ToolHandler
}

// Register adds a tool to the server in registration order.
func (s *Server) Register(t Tool) {
	if s.allTools == nil {
		s.allTools = make(map[string]Tool)
	}
	if _, exists := s.allTools[t.Name]; !exists {
		s.allOrder = append(s.allOrder, t.Name)
	}
	s.allTools[t.Name] = t
	if s.tools == nil {
		s.tools = make(map[string]Tool)
	}
	if _, exists := s.tools[t.Name]; !exists {
		s.order = append(s.order, t.Name)
	}
	s.tools[t.Name] = t
}

// RegisterLegacy registers a hidden backward-compatible tool alias that remains
// callable via CallTool and tools/call without appearing in tools/list.
func (s *Server) RegisterLegacy(name string, h ToolHandler) {
	if s.legacyHandlers == nil {
		s.legacyHandlers = make(map[string]ToolHandler)
	}
	s.legacyHandlers[name] = h
}

// SetProfile filters the exposed tools/list catalog to "all" (40), "live2d" (37),
// or "pixel" (10). Legacy alias handlers remain callable regardless of profile.
func (s *Server) SetProfile(profile string) error {
	p := strings.ToLower(strings.TrimSpace(profile))
	if p == "" {
		p = "all"
	}
	var allowed func(name string) bool
	switch p {
	case "all":
		allowed = func(string) bool { return true }
	case "live2d":
		allowed = func(name string) bool {
			switch name {
			case "workbench_painting_replay", "workbench_pixel_studio", "workbench_pet_package":
				return false
			default:
				return true
			}
		}
	case "pixel":
		pixelSet := map[string]bool{
			"workbench_capabilities":     true,
			"workbench_init":             true,
			"workbench_fork_drawing":     true,
			"workbench_inspect":          true,
			"workbench_pick":             true,
			"workbench_preview_edit":     true,
			"workbench_commit":           true,
			"workbench_restore_revision": true,
			"workbench_export_drawing":   true,
			"workbench_pixel_studio":     true,
		}
		allowed = func(name string) bool { return pixelSet[name] }
	default:
		return fmt.Errorf("unsupported MCP profile %q (expected all|live2d|pixel)", profile)
	}
	s.profile = p
	s.order = s.order[:0]
	s.tools = make(map[string]Tool, len(s.allOrder))
	for _, name := range s.allOrder {
		if allowed(name) {
			s.order = append(s.order, name)
			s.tools[name] = s.allTools[name]
		}
	}
	return nil
}

// Profile returns the active MCP tool catalog profile ("all", "live2d", or "pixel").
func (s *Server) Profile() string {
	if s.profile == "" {
		return "all"
	}
	return s.profile
}

// Tools returns all registered tools in deterministic registration order.
func (s *Server) Tools() []Tool {
	out := make([]Tool, 0, len(s.order))
	for _, name := range s.order {
		out = append(out, s.tools[name])
	}
	return out
}

// ToolNames returns all registered tool names in registration order.
func (s *Server) ToolNames() []string {
	return append([]string(nil), s.order...)
}

// CallTool invokes a named tool (or hidden legacy alias) directly.
func (s *Server) CallTool(name string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	if t, ok := s.tools[name]; ok {
		return t.Handler(args)
	}
	if t, ok := s.allTools[name]; ok {
		return t.Handler(args)
	}
	if h, ok := s.legacyHandlers[name]; ok {
		return h(args)
	}
	return nil, fmt.Errorf("unknown tool: %s", name)
}

func (s *Server) hasCallableTool(name string) bool {
	if _, ok := s.tools[name]; ok {
		return true
	}
	if _, ok := s.allTools[name]; ok {
		return true
	}
	_, ok := s.legacyHandlers[name]
	return ok
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func hasID(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// HandleMessage processes one JSON-RPC 2.0 request or notification.
// For notifications (no id), it returns (nil, nil).
func (s *Server) HandleMessage(raw []byte) ([]byte, error) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		resp := rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		}
		return json.Marshal(resp)
	}

	// Notifications have no id and expect no reply.
	if !hasID(req.ID) {
		return nil, nil
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if len(req.Params) > 0 {
			_ = json.Unmarshal(req.Params, &params)
		}
		version := params.ProtocolVersion
		if version == "" {
			version = "2024-11-05"
		}
		return json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": version,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": ServerName, "version": ServerVersion},
			},
		})

	case "ping":
		return json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		})

	case "tools/list":
		return json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": s.Tools()},
		})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return json.Marshal(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			})
		}
		if !s.hasCallableTool(params.Name) {
			return json.Marshal(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "unknown tool: " + params.Name},
			})
		}
		result, err := s.CallTool(params.Name, params.Arguments)
		if err != nil {
			return json.Marshal(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": err.Error()},
					},
					"isError": true,
				},
			})
		}
		textBytes, err := json.Marshal(result)
		if err != nil {
			return json.Marshal(rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "marshal tool result: " + err.Error()},
					},
					"isError": true,
				},
			})
		}
		return json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(textBytes)},
				},
				"structuredContent": result,
				"isError":           false,
			},
		})

	default:
		return json.Marshal(rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		})
	}
}

// Serve runs the newline-delimited JSON-RPC 2.0 loop over r and w until EOF.
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64*1024)
	bw := bufio.NewWriterSize(w, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				resp, herr := s.HandleMessage(trimmed)
				if herr != nil {
					return herr
				}
				if len(resp) > 0 {
					if _, werr := bw.Write(resp); werr != nil {
						return werr
					}
					if werr := bw.WriteByte('\n'); werr != nil {
						return werr
					}
					if werr := bw.Flush(); werr != nil {
						return werr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// --- Typed argument extraction helpers for tool handlers ---

func reqString(args map[string]any, key string) (string, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return "", fmt.Errorf("missing required parameter %q", key)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("parameter %q must be a string", key)
	}
	return s, nil
}

func optString(args map[string]any, key, def string) (string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, false, nil
	}
	s, ok := v.(string)
	if !ok {
		return "", false, fmt.Errorf("parameter %q must be a string", key)
	}
	return s, true, nil
}

func optBool(args map[string]any, key string, def bool) (bool, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, false, fmt.Errorf("parameter %q must be a boolean", key)
	}
	return b, true, nil
}

func optBoolPtr(args map[string]any, key string) (*bool, error) {
	b, present, err := optBool(args, key, false)
	if err != nil || !present {
		return nil, err
	}
	return &b, nil
}

func reqInt(args map[string]any, key string) (int, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return 0, fmt.Errorf("missing required parameter %q", key)
	}
	if _, isBool := v.(bool); isBool {
		return 0, fmt.Errorf("parameter %q must be an integer", key)
	}
	i, ok := asInt(v)
	if !ok {
		return 0, fmt.Errorf("parameter %q must be an integer", key)
	}
	return i, nil
}

func optInt(args map[string]any, key string, def int) (int, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, false, nil
	}
	if _, isBool := v.(bool); isBool {
		return 0, false, fmt.Errorf("parameter %q must be an integer", key)
	}
	i, ok := asInt(v)
	if !ok {
		return 0, false, fmt.Errorf("parameter %q must be an integer", key)
	}
	return i, true, nil
}

func optIntPtr(args map[string]any, key string) (*int, error) {
	v, present, err := optInt(args, key, 0)
	if err != nil || !present {
		return nil, err
	}
	return &v, nil
}

func optFloat(args map[string]any, key string, def float64) (float64, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return def, false, nil
	}
	if _, isBool := v.(bool); isBool {
		return 0, false, fmt.Errorf("parameter %q must be a number", key)
	}
	f, ok := asFloat(v)
	if !ok {
		return 0, false, fmt.Errorf("parameter %q must be a number", key)
	}
	return f, true, nil
}

func optFloatPtr(args map[string]any, key string) (*float64, error) {
	v, present, err := optFloat(args, key, 0)
	if err != nil || !present {
		return nil, err
	}
	return &v, nil
}

func optMap(args map[string]any, key string) (map[string]any, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false, fmt.Errorf("parameter %q must be an object", key)
	}
	return m, true, nil
}

func reqMap(args map[string]any, key string) (map[string]any, error) {
	m, ok, err := optMap(args, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("missing required parameter %q", key)
	}
	return m, nil
}

func optStringMap(args map[string]any, key string) (map[string]string, bool, error) {
	m, ok, err := optMap(args, key)
	if err != nil || !ok {
		return nil, ok, err
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			return nil, false, fmt.Errorf("parameter %q[%q] must be a string", key, k)
		}
		out[k] = s
	}
	return out, true, nil
}

func optStringSlice(args map[string]any, key string) ([]string, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case []string:
		return t, true, nil
	case []any:
		out := make([]string, len(t))
		for i, item := range t {
			s, ok := item.(string)
			if !ok {
				return nil, false, fmt.Errorf("parameter %q[%d] must be a string", key, i)
			}
			out[i] = s
		}
		return out, true, nil
	default:
		return nil, false, fmt.Errorf("parameter %q must be a list of strings", key)
	}
}

func optIntSlice(args map[string]any, key string) ([]int, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case []int:
		return t, true, nil
	case []any:
		out := make([]int, len(t))
		for i, item := range t {
			n, ok := asInt(item)
			if !ok {
				return nil, false, fmt.Errorf("parameter %q[%d] must be an integer", key, i)
			}
			out[i] = n
		}
		return out, true, nil
	default:
		return nil, false, fmt.Errorf("parameter %q must be a list of integers", key)
	}
}

func optFloatSlice(args map[string]any, key string) ([]float64, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case []float64:
		return t, true, nil
	case []any:
		out := make([]float64, len(t))
		for i, item := range t {
			f, ok := asFloat(item)
			if !ok {
				return nil, false, fmt.Errorf("parameter %q[%d] must be a number", key, i)
			}
			out[i] = f
		}
		return out, true, nil
	default:
		return nil, false, fmt.Errorf("parameter %q must be a list of numbers", key)
	}
}

func optMapSlice(args map[string]any, key string) ([]map[string]any, bool, error) {
	v, ok := args[key]
	if !ok || v == nil {
		return nil, false, nil
	}
	switch t := v.(type) {
	case []map[string]any:
		return t, true, nil
	case []any:
		out := make([]map[string]any, len(t))
		for i, item := range t {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false, fmt.Errorf("parameter %q[%d] must be an object", key, i)
			}
			out[i] = m
		}
		return out, true, nil
	default:
		return nil, false, fmt.Errorf("parameter %q must be a list of objects", key)
	}
}

func parseInt4(v any, label string) ([4]int, error) {
	var out [4]int
	switch t := v.(type) {
	case [4]int:
		return t, nil
	case []int:
		if len(t) != 4 {
			return out, fmt.Errorf("%s must have 4 integers", label)
		}
		copy(out[:], t)
		return out, nil
	case []any:
		if len(t) != 4 {
			return out, fmt.Errorf("%s must have 4 integers", label)
		}
		for i, item := range t {
			n, ok := asInt(item)
			if !ok {
				return out, fmt.Errorf("%s[%d] must be an integer", label, i)
			}
			out[i] = n
		}
		return out, nil
	default:
		return out, fmt.Errorf("%s must be a 4-integer tuple", label)
	}
}

func parseInt2(v any, label string) ([2]int, error) {
	var out [2]int
	switch t := v.(type) {
	case [2]int:
		return t, nil
	case []int:
		if len(t) != 2 {
			return out, fmt.Errorf("%s must have 2 integers", label)
		}
		out[0], out[1] = t[0], t[1]
		return out, nil
	case []any:
		if len(t) != 2 {
			return out, fmt.Errorf("%s must have 2 integers", label)
		}
		for i, item := range t {
			n, ok := asInt(item)
			if !ok {
				return out, fmt.Errorf("%s[%d] must be an integer", label, i)
			}
			out[i] = n
		}
		return out, nil
	default:
		return out, fmt.Errorf("%s must be a 2-integer tuple", label)
	}
}

func parseFloat2(v any, label string) ([2]float64, error) {
	var out [2]float64
	switch t := v.(type) {
	case [2]float64:
		return t, nil
	case []float64:
		if len(t) != 2 {
			return out, fmt.Errorf("%s must have 2 numbers", label)
		}
		out[0], out[1] = t[0], t[1]
		return out, nil
	case []any:
		if len(t) != 2 {
			return out, fmt.Errorf("%s must have 2 numbers", label)
		}
		for i, item := range t {
			f, ok := asFloat(item)
			if !ok {
				return out, fmt.Errorf("%s[%d] must be a number", label, i)
			}
			out[i] = f
		}
		return out, nil
	default:
		return out, fmt.Errorf("%s must be a 2-number pair", label)
	}
}

func parsePoseMap(v any, label string) (map[string][]float64, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an object mapping parameter names to [x, y]", label)
	}
	out := make(map[string][]float64, len(m))
	for k, val := range m {
		switch t := val.(type) {
		case []float64:
			out[k] = t
		case []any:
			row := make([]float64, len(t))
			for i, item := range t {
				f, ok := asFloat(item)
				if !ok {
					return nil, fmt.Errorf("%s[%q][%d] must be a number", label, k, i)
				}
				row[i] = f
			}
			out[k] = row
		default:
			return nil, fmt.Errorf("%s[%q] must be a list of numbers", label, k)
		}
	}
	return out, nil
}

func validateEnum(val string, allowed ...string) bool {
	for _, a := range allowed {
		if val == a {
			return true
		}
	}
	return false
}

func joinCSVInts(vals []int) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, ",")
}
