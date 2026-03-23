package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/gorilla/websocket"
)

type PterodactylClient struct {
	cfg        PterodactylConfig
	httpClient *http.Client
}

type apiErrorEnvelope struct {
	Errors []struct {
		Code   string `json:"code"`
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"errors"`
}

type ServerDetailsResponse struct {
	Object     string                  `json:"object"`
	Attributes ServerDetailsAttributes `json:"attributes"`
}

type ServerDetailsAttributes struct {
	Identifier     string              `json:"identifier"`
	Name           string              `json:"name"`
	Description    string              `json:"description"`
	Status         string              `json:"status"`
	IsSuspended    bool                `json:"is_suspended"`
	IsInstalling   bool                `json:"is_installing"`
	IsTransferring bool                `json:"is_transferring"`
	Relationships  ServerRelationships `json:"relationships"`
}

type ServerRelationships struct {
	Allocations AllocationRelationship `json:"allocations"`
}

type AllocationRelationship struct {
	Data []AllocationData `json:"data"`
}

type AllocationData struct {
	Object     string               `json:"object"`
	Attributes AllocationAttributes `json:"attributes"`
}

type AllocationAttributes struct {
	ID        int    `json:"id"`
	IP        string `json:"ip"`
	IPAlias   string `json:"ip_alias"`
	Port      int    `json:"port"`
	Notes     string `json:"notes"`
	IsDefault bool   `json:"is_default"`
}

type ServerResourcesResponse struct {
	Object     string                    `json:"object"`
	Attributes ServerResourcesAttributes `json:"attributes"`
}

type ServerResourcesAttributes struct {
	CurrentState string               `json:"current_state"`
	IsSuspended  bool                 `json:"is_suspended"`
	Resources    ServerResourceValues `json:"resources"`
}

type ServerResourceValues struct {
	MemoryBytes      int64   `json:"memory_bytes"`
	MemoryLimitBytes int64   `json:"memory_limit_bytes"`
	MemoryLimit      int64   `json:"memory_limit"`
	CPUAbsolute      float64 `json:"cpu_absolute"`
	DiskBytes        int64   `json:"disk_bytes"`
	NetworkRXBytes   int64   `json:"network_rx_bytes"`
	NetworkTXBytes   int64   `json:"network_tx_bytes"`
	Uptime           int64   `json:"uptime"`
}

type websocketCredentialsResponse struct {
	Data websocketCredentials `json:"data"`
}

type websocketCredentials struct {
	Token  string `json:"token"`
	Socket string `json:"socket"`
}

type websocketMessage struct {
	Event string   `json:"event"`
	Args  []string `json:"args"`
}

var playerCountRegexes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(\d+)\s*/\s*(\d+)\b`),
	regexp.MustCompile(`(?i)there are (\d+) of a max of (\d+) players online`),
}

func NewPterodactylClient(cfg PterodactylConfig) *PterodactylClient {
	return &PterodactylClient{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: effectiveRequestTimeout(cfg.RequestTimeout),
		},
	}
}

func (c *PterodactylClient) GetServerDetails(ctx context.Context) (ServerDetailsResponse, error) {
	var response ServerDetailsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/client/servers/"+c.cfg.ServerID+"?include=allocations", nil, &response)
	return response, err
}

func (c *PterodactylClient) GetServerResources(ctx context.Context) (ServerResourcesResponse, error) {
	var response ServerResourcesResponse
	err := c.doJSON(ctx, http.MethodGet, c.serverResourcesPath(), nil, &response)
	return response, err
}

func (c *PterodactylClient) serverResourcesPath() string {
	return "/api/client/servers/" + c.cfg.ServerID + "/resources"
}

func (c *PterodactylClient) SetPowerState(ctx context.Context, signal string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/client/servers/"+c.cfg.ServerID+"/power", map[string]string{"signal": signal}, nil)
}

func (c *PterodactylClient) SendConsoleCommand(ctx context.Context, command string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/client/servers/"+c.cfg.ServerID+"/command", map[string]string{"command": command}, nil)
}

func (c *PterodactylClient) CreateBackup(ctx context.Context) (string, error) {
	resources, err := c.GetServerResources(ctx)
	if err != nil {
		return "", err
	}

	if strings.ToLower(resources.Attributes.CurrentState) != "running" {
		return "", fmt.Errorf("the server is not running (state: %s)", formatStateLabel(resources.Attributes.CurrentState))
	}

	line, err := c.sendConsoleCommandAndWait(ctx, "/backup start", func(output string) bool {
		lower := strings.ToLower(output)
		return strings.Contains(lower, "backup") || strings.Contains(lower, "saved") || strings.Contains(lower, "compress") || strings.Contains(lower, "archive")
	})
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(line), nil
}

func (c *PterodactylClient) ListPlayers(ctx context.Context) (string, int, int, error) {
	resources, err := c.GetServerResources(ctx)
	if err != nil {
		return "", 0, 0, err
	}

	if strings.ToLower(resources.Attributes.CurrentState) != "running" {
		return "", 0, 0, fmt.Errorf("the server is not running (state: %s)", formatStateLabel(resources.Attributes.CurrentState))
	}

	line, err := c.sendConsoleCommandAndWait(ctx, "list", func(output string) bool {
		_, _, parseErr := parseOnlinePlayers(output)
		return parseErr == nil
	})
	if err != nil {
		return "", 0, 0, err
	}

	online, maxPlayers, err := parseOnlinePlayers(line)
	if err != nil {
		return line, 0, 0, err
	}

	return strings.TrimSpace(line), online, maxPlayers, nil
}

func (c *PterodactylClient) sendConsoleCommandAndWait(ctx context.Context, command string, matcher func(output string) bool) (string, error) {
	credentials, err := c.getWebsocketCredentials(ctx)
	if err != nil {
		return "", err
	}

	headers := http.Header{}
	headers.Set("Origin", websocketOrigin(c.cfg.PanelURL))

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, credentials.Socket, headers)
	if err != nil {
		return "", fmt.Errorf("websocket connection failed: %w", err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetWriteDeadline(deadline)
		_ = conn.SetReadDeadline(deadline)
	}

	if err := conn.WriteJSON(websocketMessage{
		Event: "auth",
		Args:  []string{credentials.Token},
	}); err != nil {
		return "", fmt.Errorf("websocket auth request failed: %w", err)
	}

	authenticated := false
	for !authenticated {
		message, err := readWebsocketMessage(conn)
		if err != nil {
			return "", err
		}

		switch message.Event {
		case "auth success":
			authenticated = true
		case "jwt error":
			return "", fmt.Errorf("websocket authentication rejected")
		case "daemon message":
			if text := firstArg(message.Args); text != "" {
				log.Printf("[ptero/ws] %s", text)
			}
		}
	}

	if err := conn.WriteJSON(websocketMessage{
		Event: "send command",
		Args:  []string{command},
	}); err != nil {
		return "", fmt.Errorf("websocket command failed: %w", err)
	}

	for {
		message, err := readWebsocketMessage(conn)
		if err != nil {
			return "", err
		}

		switch message.Event {
		case "console output":
			for _, arg := range message.Args {
				cleaned := strings.TrimSpace(arg)
				if cleaned == "" {
					continue
				}
				if matcher == nil || matcher(cleaned) {
					return cleaned, nil
				}
			}
		case "jwt error":
			return "", fmt.Errorf("websocket authentication expired")
		case "token expired":
			return "", fmt.Errorf("websocket token expired before receiving console output")
		case "daemon message":
			if text := firstArg(message.Args); text != "" {
				log.Printf("[ptero/ws] %s", text)
			}
		}
	}
}

func (c *PterodactylClient) getWebsocketCredentials(ctx context.Context) (websocketCredentials, error) {
	var response websocketCredentialsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/client/servers/"+c.cfg.ServerID+"/websocket", nil, &response)
	return response.Data, err
}

func (c *PterodactylClient) doJSON(ctx context.Context, method, path string, body interface{}, dst interface{}) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.cfg.PanelURL+path, reader)
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	req.Header.Set("Accept", "Application/vnd.pterodactyl.v1+json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decodeAPIError(resp)
	}

	if dst == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(ioutil.Discard, resp.Body)
		return nil
	}

	responseBody, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if len(responseBody) == 0 {
		return nil
	}

	if err := json.Unmarshal(responseBody, dst); err != nil {
		preview := strings.TrimSpace(string(responseBody))
		if len(preview) > 120 {
			preview = preview[:120] + "..."
		}

		if strings.HasPrefix(strings.ToLower(preview), "<!doctype") || strings.HasPrefix(strings.ToLower(preview), "<html") || strings.HasPrefix(preview, "<") {
			return fmt.Errorf("unexpected HTML response from %s%s; check PTERODACTYL_PANEL_URL (must be panel root, not /server): %s", c.cfg.PanelURL, path, preview)
		}

		return fmt.Errorf("invalid JSON response from %s%s: %w", c.cfg.PanelURL, path, err)
	}

	return nil
}

func decodeAPIError(resp *http.Response) error {
	body, _ := ioutil.ReadAll(resp.Body)

	var envelope apiErrorEnvelope
	if err := json.Unmarshal(body, &envelope); err == nil && len(envelope.Errors) > 0 {
		first := envelope.Errors[0]
		if first.Detail != "" {
			return fmt.Errorf("api %s %s: %s", resp.Status, first.Code, first.Detail)
		}
	}

	if text := strings.TrimSpace(string(body)); text != "" {
		return fmt.Errorf("api %s: %s", resp.Status, text)
	}

	return fmt.Errorf("api request failed with status %s", resp.Status)
}

func readWebsocketMessage(conn *websocket.Conn) (websocketMessage, error) {
	var message websocketMessage
	if err := conn.ReadJSON(&message); err != nil {
		return websocketMessage{}, err
	}
	return message, nil
}

func websocketOrigin(panelURL string) string {
	parsed, err := url.Parse(panelURL)
	if err != nil {
		return panelURL
	}
	return parsed.Scheme + "://" + parsed.Host
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return strings.TrimSpace(args[0])
}

func parseOnlinePlayers(out string) (int, int, error) {
	cleaned := strings.TrimSpace(out)

	for _, re := range playerCountRegexes {
		match := re.FindStringSubmatch(cleaned)
		if len(match) != 3 {
			continue
		}

		online, err := strconv.Atoi(match[1])
		if err != nil {
			return 0, 0, err
		}

		maxPlayers, err := strconv.Atoi(match[2])
		if err != nil {
			return 0, 0, err
		}

		return online, maxPlayers, nil
	}

	return 0, 0, fmt.Errorf("unrecognized list output: %q", cleaned)
}

func (r ServerDetailsResponse) DefaultAllocation() *AllocationAttributes {
	for _, allocation := range r.Attributes.Relationships.Allocations.Data {
		if allocation.Attributes.IsDefault {
			copy := allocation.Attributes
			return &copy
		}
	}

	if len(r.Attributes.Relationships.Allocations.Data) == 0 {
		return nil
	}

	copy := r.Attributes.Relationships.Allocations.Data[0].Attributes
	return &copy
}
