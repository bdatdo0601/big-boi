package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	fleetplugin "github.com/bdatdo0601/big-boi/fleet-plugin"
	"github.com/bdatdo0601/big-boi/internal/fleetassistant"
)

const fleetHooksProbeTimeout = 2 * time.Second

type manifestMCPServer struct {
	Name                 string   `json:"name"`
	URL                  string   `json:"url"`
	Transport            string   `json:"transport"`
	OS                   []string `json:"os"`
	Exposure             string   `json:"exposure"`
	LoadMode             string   `json:"load_mode"`
	ApprovalPolicy       string   `json:"approval_policy"`
	RequireApprovalTools []string `json:"require_approval_tools"`
	Tags                 []string `json:"tags"`
}

type manifestStreamSource struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	OS             []string `json:"os"`
	DefaultChannel string   `json:"default_channel"`
}

type manifestPullSource struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	IntervalMinutes int    `json:"interval_minutes"`
	URL             string `json:"url"`
	DefaultChannel  string `json:"default_channel"`
}

type manifestPushSource struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	ForwardOnly    bool   `json:"forward_only"`
	ForwardURL     string `json:"forward_url"`
	DefaultChannel string `json:"default_channel"`
}

type manifestPrerequisite struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	OS          []string `json:"os"`
	Optional    bool     `json:"optional"`
	BrewFormula string   `json:"brew_formula"`
	ProbePath   string   `json:"probe_path"`
	App         string   `json:"app"`
	Help        string   `json:"help"`
}

type embeddedManifest struct {
	Name          string                 `json:"name"`
	Version       string                 `json:"version"`
	Capabilities  []string               `json:"capabilities"`
	MCP           manifestMCPServer      `json:"mcp"`
	MCPServers    []manifestMCPServer    `json:"mcp_servers"`
	Prerequisites []manifestPrerequisite `json:"prerequisites"`
	Skills        []string               `json:"skills"`
	Events        struct {
		EmitsPrefix   string                 `json:"emits_prefix"`
		Subscribes    []string               `json:"subscribes"`
		StreamSources []manifestStreamSource `json:"stream_sources"`
		PullSources   []manifestPullSource   `json:"pull_sources"`
		PushSources   []manifestPushSource   `json:"push_sources"`
	} `json:"events"`
}

// FleetHookTool describes one live MCP tool exposed by Big Boi.
type FleetHookTool struct {
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	ReadOnly         bool   `json:"readOnly"`
	RequiresApproval bool   `json:"requiresApproval"`
}

// FleetHookMCPServer summarizes one Big Boi MCP server, its live tools, and its Fleet hook status.
type FleetHookMCPServer struct {
	Name                 string          `json:"name"`
	EndpointPath         string          `json:"endpointPath"`
	ManifestURL          string          `json:"manifestUrl"`
	Transport            string          `json:"transport"`
	Exposure             string          `json:"exposure,omitempty"`
	LoadMode             string          `json:"loadMode,omitempty"`
	ApprovalPolicy       string          `json:"approvalPolicy,omitempty"`
	RequireApprovalTools []string        `json:"requireApprovalTools"`
	Tags                 []string        `json:"tags"`
	OS                   []string        `json:"os"`
	HostSupported        bool            `json:"hostSupported"`
	LinkedProviders      []string        `json:"linkedProviders"`
	LinkedSkills         []string        `json:"linkedSkills"`
	LocalReady           bool            `json:"localReady"`
	LocalError           string          `json:"localError,omitempty"`
	Tools                []FleetHookTool `json:"tools"`
	FleetHooked          bool            `json:"fleetHooked"`
	FleetState           string          `json:"fleetState,omitempty"`
	FleetToolCount       int             `json:"fleetToolCount"`
	FleetError           string          `json:"fleetError,omitempty"`
}

// FleetHookSkill summarizes one embedded Big Boi skill bundle and whether Fleet has it synced.
type FleetHookSkill struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Exposure    string   `json:"exposure,omitempty"`
	MCPServers  []string `json:"mcpServers"`
	Markdown    string   `json:"markdown"`
	FleetHooked bool     `json:"fleetHooked"`
	FleetSource string   `json:"fleetSource,omitempty"`
}

// FleetHookStreamSource summarizes an SSE stream hook declared in manifest.json.
type FleetHookStreamSource struct {
	Name           string   `json:"name"`
	URL            string   `json:"url"`
	OS             []string `json:"os"`
	HostSupported  bool     `json:"hostSupported"`
	DefaultChannel string   `json:"defaultChannel,omitempty"`
}

// FleetHookPullSource summarizes a pull adapter hook declared in manifest.json.
type FleetHookPullSource struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	IntervalMinutes int    `json:"intervalMinutes"`
	URL             string `json:"url"`
	DefaultChannel  string `json:"defaultChannel,omitempty"`
}

// FleetHookPushSource summarizes a forwarded push webhook hook declared in manifest.json.
type FleetHookPushSource struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	ForwardOnly    bool   `json:"forwardOnly"`
	ForwardURL     string `json:"forwardUrl"`
	DefaultChannel string `json:"defaultChannel,omitempty"`
}

// FleetHookPrerequisite summarizes a host binary or permission requirement declared in manifest.json.
type FleetHookPrerequisite struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Name           string   `json:"name,omitempty"`
	Description    string   `json:"description,omitempty"`
	OS             []string `json:"os"`
	Optional       bool     `json:"optional"`
	HostApplicable bool     `json:"hostApplicable"`
	BrewFormula    string   `json:"brewFormula,omitempty"`
	ProbePath      string   `json:"probePath,omitempty"`
	App            string   `json:"app,omitempty"`
	Help           string   `json:"help,omitempty"`
}

// FleetHooksResponse is returned by GET /api/fleet-hooks for Studio inspection.
type FleetHooksResponse struct {
	Plugin struct {
		Name         string   `json:"name"`
		Version      string   `json:"version"`
		OS           string   `json:"os"`
		Capabilities []string `json:"capabilities"`
	} `json:"plugin"`
	Fleet struct {
		Reachable bool   `json:"reachable"`
		FleetURL  string `json:"fleetUrl"`
		Error     string `json:"error,omitempty"`
	} `json:"fleet"`
	MCPServers []FleetHookMCPServer `json:"mcpServers"`
	Skills     []FleetHookSkill     `json:"skills"`
	EventHooks struct {
		EmitsPrefix   string                  `json:"emitsPrefix"`
		Subscribes    []string                `json:"subscribes"`
		StreamSources []FleetHookStreamSource `json:"streamSources"`
		PullSources   []FleetHookPullSource   `json:"pullSources"`
		PushSources   []FleetHookPushSource   `json:"pushSources"`
	} `json:"eventHooks"`
	Prerequisites []FleetHookPrerequisite `json:"prerequisites"`
}

func registerFleetHooksRoutes(
	mux *http.ServeMux,
	cfg Config,
	mcpHandlers map[string]http.Handler,
	requireAuth func(http.HandlerFunc) http.HandlerFunc,
) {
	mux.HandleFunc("GET /api/fleet-hooks", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		resp, err := buildFleetHooksResponse(r.Context(), cfg, mcpHandlers)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, resp)
	}))
}

func buildFleetHooksResponse(
	ctx context.Context,
	cfg Config,
	mcpHandlers map[string]http.Handler,
) (FleetHooksResponse, error) {
	var out FleetHooksResponse
	manifestBytes, err := fs.ReadFile(fleetplugin.FS, "manifest.json")
	if err != nil {
		return out, err
	}
	var mf embeddedManifest
	if err := json.Unmarshal(manifestBytes, &mf); err != nil {
		return out, err
	}

	hostOS := runtime.GOOS
	out.Plugin.Name = cmp.Or(strings.TrimSpace(mf.Name), "big-boi")
	out.Plugin.Version = cmp.Or(strings.TrimSpace(mf.Version), "2.0.0")
	out.Plugin.OS = hostOS
	out.Plugin.Capabilities = nonNilStrings(mf.Capabilities)
	out.Fleet.FleetURL = cmp.Or(strings.TrimSpace(cfg.FleetUIURL), "https://fleet.datbdo.com")

	skills := loadEmbeddedSkills(mf.Skills)
	servers := collectManifestServers(mf)

	probeCtx, cancel := context.WithTimeout(ctx, fleetHooksProbeTimeout)
	defer cancel()

	var (
		wg          sync.WaitGroup
		toolsBySrv  = make(map[string]localMCPProbeResult, len(servers))
		toolsMu     sync.Mutex
		fleetMCP    []fleetassistant.MCPStatus
		fleetSkills []fleetassistant.SkillSummary
		fleetErr    string
		fleetOK     bool
	)

	for _, srv := range servers {
		handler := mcpHandlers[srv.Name]
		wg.Add(1)
		go func(spec serverSpecWithEndpoint, h http.Handler) {
			defer wg.Done()
			res := probeLocalMCPTools(probeCtx, h, spec.EndpointPath, spec.RequireApprovalTools)
			toolsMu.Lock()
			toolsBySrv[spec.Name] = res
			toolsMu.Unlock()
		}(serverWithEndpoint(srv), handler)
	}

	if cfg.FleetAssistant != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses, mErr := cfg.FleetAssistant.ListMCPStatuses(probeCtx)
			sks, sErr := cfg.FleetAssistant.ListSkills(probeCtx)
			if mErr != nil || sErr != nil {
				if mErr != nil {
					fleetErr = mErr.Error()
				} else {
					fleetErr = sErr.Error()
				}
				return
			}
			fleetMCP = statuses
			fleetSkills = sks
			fleetOK = true
		}()
	} else {
		fleetErr = "Fleet Assistant client not configured"
	}

	wg.Wait()

	out.Fleet.Reachable = fleetOK
	if !fleetOK {
		out.Fleet.Error = fleetErr
	}

	fleetMCPByName := make(map[string]fleetassistant.MCPStatus, len(fleetMCP))
	for _, st := range fleetMCP {
		fleetMCPByName[strings.ToLower(strings.TrimSpace(st.Name))] = st
	}
	fleetSkillByName := make(map[string]fleetassistant.SkillSummary, len(fleetSkills))
	for _, sk := range fleetSkills {
		fleetSkillByName[strings.ToLower(strings.TrimSpace(sk.Name))] = sk
	}

	for i := range skills {
		if fsk, ok := fleetSkillByName[strings.ToLower(skills[i].Name)]; ok {
			skills[i].FleetHooked = true
			skills[i].FleetSource = cmp.Or(strings.TrimSpace(fsk.Source), strings.TrimSpace(fsk.PluginName), "fleet")
		}
	}
	out.Skills = skills

	out.MCPServers = make([]FleetHookMCPServer, 0, len(servers))
	for _, srv := range servers {
		endpointPath := extractURLPath(srv.URL)
		probe := toolsBySrv[srv.Name]
		item := FleetHookMCPServer{
			Name:                 srv.Name,
			EndpointPath:         endpointPath,
			ManifestURL:          srv.URL,
			Transport:            cmp.Or(srv.Transport, "streamable-http"),
			Exposure:             srv.Exposure,
			LoadMode:             srv.LoadMode,
			ApprovalPolicy:       srv.ApprovalPolicy,
			RequireApprovalTools: nonNilStrings(srv.RequireApprovalTools),
			Tags:                 nonNilStrings(srv.Tags),
			OS:                   nonNilStrings(srv.OS),
			HostSupported:        isOSAllowed(srv.OS, hostOS),
			LinkedProviders:      linkedProvidersForMCP(srv.Name),
			LinkedSkills:         linkedSkillsForMCP(srv.Name, skills),
			LocalReady:           probe.Ready,
			LocalError:           probe.Error,
			Tools:                probe.Tools,
		}
		if item.Tools == nil {
			item.Tools = []FleetHookTool{}
		}
		if fst, ok := fleetMCPByName[strings.ToLower(srv.Name)]; ok {
			item.FleetHooked = true
			item.FleetToolCount = fst.ToolCount
			item.FleetError = fst.Error
			item.FleetState = deriveFleetMCPState(fst)
		}
		out.MCPServers = append(out.MCPServers, item)
	}

	out.EventHooks.EmitsPrefix = mf.Events.EmitsPrefix
	out.EventHooks.Subscribes = nonNilStrings(mf.Events.Subscribes)
	out.EventHooks.StreamSources = make([]FleetHookStreamSource, 0, len(mf.Events.StreamSources))
	for _, ss := range mf.Events.StreamSources {
		out.EventHooks.StreamSources = append(out.EventHooks.StreamSources, FleetHookStreamSource{
			Name:           ss.Name,
			URL:            ss.URL,
			OS:             nonNilStrings(ss.OS),
			HostSupported:  isOSAllowed(ss.OS, hostOS),
			DefaultChannel: ss.DefaultChannel,
		})
	}
	out.EventHooks.PullSources = make([]FleetHookPullSource, 0, len(mf.Events.PullSources))
	for _, ps := range mf.Events.PullSources {
		out.EventHooks.PullSources = append(out.EventHooks.PullSources, FleetHookPullSource(ps))
	}
	out.EventHooks.PushSources = make([]FleetHookPushSource, 0, len(mf.Events.PushSources))
	for _, ps := range mf.Events.PushSources {
		out.EventHooks.PushSources = append(out.EventHooks.PushSources, FleetHookPushSource(ps))
	}

	out.Prerequisites = make([]FleetHookPrerequisite, 0, len(mf.Prerequisites))
	for _, pr := range mf.Prerequisites {
		out.Prerequisites = append(out.Prerequisites, FleetHookPrerequisite{
			ID:             pr.ID,
			Kind:           pr.Kind,
			Name:           pr.Name,
			Description:    pr.Description,
			OS:             nonNilStrings(pr.OS),
			Optional:       pr.Optional,
			HostApplicable: isOSAllowed(pr.OS, hostOS),
			BrewFormula:    pr.BrewFormula,
			ProbePath:      pr.ProbePath,
			App:            pr.App,
			Help:           pr.Help,
		})
	}

	return out, nil
}

type localMCPProbeResult struct {
	Ready bool
	Error string
	Tools []FleetHookTool
}

type serverSpecWithEndpoint struct {
	manifestMCPServer
	EndpointPath string
}

func serverWithEndpoint(srv manifestMCPServer) serverSpecWithEndpoint {
	return serverSpecWithEndpoint{
		manifestMCPServer: srv,
		EndpointPath:      extractURLPath(srv.URL),
	}
}

func probeLocalMCPTools(ctx context.Context, handler http.Handler, endpointPath string, requireApproval []string) localMCPProbeResult {
	if handler == nil {
		return localMCPProbeResult{Ready: false, Error: "handler not registered", Tools: []FleetHookTool{}}
	}
	approvalSet := make(map[string]bool, len(requireApproval))
	for _, name := range requireApproval {
		approvalSet[strings.TrimSpace(name)] = true
	}
	reqPath := cmp.Or(endpointPath, "/mcp")
	req := httptest.NewRequest(http.MethodPost, reqPath, bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return localMCPProbeResult{
			Ready: false,
			Error: "HTTP " + itoa(rec.Code),
			Tools: []FleetHookTool{},
		}
	}
	var rpcResp struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Annotations *struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rpcResp); err != nil {
		return localMCPProbeResult{Ready: false, Error: err.Error(), Tools: []FleetHookTool{}}
	}
	if rpcResp.Error != nil {
		return localMCPProbeResult{Ready: false, Error: rpcResp.Error.Message, Tools: []FleetHookTool{}}
	}
	tools := make([]FleetHookTool, 0, len(rpcResp.Result.Tools))
	for _, t := range rpcResp.Result.Tools {
		ro := t.Annotations != nil && t.Annotations.ReadOnlyHint
		tools = append(tools, FleetHookTool{
			Name:             t.Name,
			Description:      t.Description,
			ReadOnly:         ro,
			RequiresApproval: approvalSet[t.Name],
		})
	}
	return localMCPProbeResult{Ready: true, Tools: tools}
}

func collectManifestServers(mf embeddedManifest) []manifestMCPServer {
	var out []manifestMCPServer
	if strings.TrimSpace(mf.MCP.URL) != "" {
		primary := mf.MCP
		primary.Name = cmp.Or(strings.TrimSpace(primary.Name), strings.TrimSpace(mf.Name), "big-boi")
		out = append(out, primary)
	}
	out = append(out, mf.MCPServers...)
	return out
}

func loadEmbeddedSkills(skillPaths []string) []FleetHookSkill {
	out := make([]FleetHookSkill, 0, len(skillPaths))
	for _, rel := range skillPaths {
		cleanRel := strings.TrimPrefix(strings.TrimSpace(rel), "./")
		if cleanRel == "" {
			continue
		}
		mdPath := path.Join(cleanRel, "SKILL.md")
		raw, err := fs.ReadFile(fleetplugin.FS, mdPath)
		if err != nil {
			continue
		}
		slug := path.Base(cleanRel)
		fm, body := parseSkillMarkdown(string(raw))
		name := cmp.Or(fm.Name, slug)
		out = append(out, FleetHookSkill{
			Name:        name,
			Description: fm.Description,
			Exposure:    fm.Exposure,
			MCPServers:  nonNilStrings(fm.MCPServers),
			Markdown:    strings.TrimSpace(body),
		})
	}
	return out
}

type skillFrontmatter struct {
	Name        string
	Description string
	Exposure    string
	MCPServers  []string
}

func parseSkillMarkdown(raw string) (skillFrontmatter, string) {
	var fm skillFrontmatter
	trimmed := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(trimmed, "---\n") {
		return fm, trimmed
	}
	rest := trimmed[4:]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx == -1 {
		return fm, trimmed
	}
	header := rest[:endIdx]
	body := rest[endIdx+5:]

	lines := strings.Split(header, "\n")
	var currentListKey string
	for _, line := range lines {
		trimLine := strings.TrimSpace(line)
		if trimLine == "" || strings.HasPrefix(trimLine, "#") {
			continue
		}
		if strings.HasPrefix(trimLine, "- ") && currentListKey == "mcp_servers" {
			item := unquoteYAMLValue(strings.TrimSpace(strings.TrimPrefix(trimLine, "- ")))
			if item != "" {
				fm.MCPServers = append(fm.MCPServers, item)
			}
			continue
		}
		currentListKey = ""
		colonIdx := strings.IndexByte(trimLine, ':')
		if colonIdx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimLine[:colonIdx])
		val := strings.TrimSpace(trimLine[colonIdx+1:])
		switch key {
		case "name":
			fm.Name = unquoteYAMLValue(val)
		case "description":
			fm.Description = unquoteYAMLValue(val)
		case "exposure":
			fm.Exposure = unquoteYAMLValue(val)
		case "mcp_servers":
			if val == "" {
				currentListKey = "mcp_servers"
			} else {
				fm.MCPServers = parseInlineYAMLList(val)
			}
		}
	}
	return fm, body
}

func parseInlineYAMLList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	if strings.TrimSpace(trimmed) == "" {
		return []string{}
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if item := unquoteYAMLValue(strings.TrimSpace(p)); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func unquoteYAMLValue(raw string) string {
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		return raw[1 : len(raw)-1]
	}
	return raw
}

func extractURLPath(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Path == "" {
		return ""
	}
	return u.Path
}

func isOSAllowed(allowed []string, hostOS string) bool {
	if len(allowed) == 0 {
		return true
	}
	return slices.Contains(allowed, hostOS)
}

func linkedProvidersForMCP(serverName string) []string {
	switch strings.ToLower(strings.TrimSpace(serverName)) {
	case "big-boi":
		return []string{"vault"}
	case "big-boi-gsuite":
		return []string{"gsuite"}
	case "big-boi-github":
		return []string{"github"}
	case "big-boi-doordash":
		return []string{"doordash"}
	case "big-boi-messages":
		return []string{"imessage", "signal", "gmessages"}
	default:
		return []string{}
	}
}

func linkedSkillsForMCP(serverName string, skills []FleetHookSkill) []string {
	out := make([]string, 0, 2)
	for _, sk := range skills {
		if slices.Contains(sk.MCPServers, serverName) {
			out = append(out, sk.Name)
		}
	}
	if serverName == "big-boi" && !slices.Contains(out, "big-boi") {
		for _, sk := range skills {
			if sk.Name == "big-boi" {
				out = append(out, sk.Name)
				break
			}
		}
	}
	return out
}

func deriveFleetMCPState(st fleetassistant.MCPStatus) string {
	if strings.TrimSpace(st.Error) != "" {
		return "error"
	}
	if st.Connected {
		return "connected"
	}
	if st.Dormant {
		return "dormant"
	}
	if strings.TrimSpace(st.Status) != "" {
		return strings.TrimSpace(st.Status)
	}
	if !st.Enabled {
		return "disabled"
	}
	return "registered"
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
