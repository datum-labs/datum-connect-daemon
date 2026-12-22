package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Config is what a device needs to keep its tunnel up. enroll writes it.
type Config struct {
	Project   string `json:"project"`
	Connector string `json:"connector"`
	PublicKey string `json:"public_key"`
	Network   string `json:"network"`
	Gateway   string `json:"gateway"`
	Binding   string `json:"binding"`
	Location  string `json:"location"`
	Authority string `json:"authority"`
	VPC       string `json:"vpc"`
	Prefix    string `json:"prefix"`
	Address   string `json:"address"`
}

func loadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config %s: %w", path, err)
	}
	if c.Authority == "" || c.VPC == "" {
		return c, fmt.Errorf("config %s has no authority or vpc", path)
	}
	return c, nil
}

const connectorClass = "connect-masque-v1"

func cmdEnroll(args []string) error {
	fl := flag.NewFlagSet("enroll", flag.ExitOnError)
	keyPath := fl.String("key", "", "this device's key file (created if missing); or use -pubkey")
	pubkey := fl.String("pubkey", "", "public key (hex) of a device whose key stays on that device")
	project := fl.String("project", "", "Datum project")
	name := fl.String("name", "", "Connector name for the device")
	network := fl.String("network", "", "gVPC network to join")
	gateway := fl.String("gateway", "", "ConnectGateway to use (default: same name as the network)")
	api := fl.String("api", "https://api.datum.net", "Datum API endpoint")
	tokenCmd := fl.String("token-cmd", "datumctl auth get-token", "command that prints a Datum API bearer token")
	out := fl.String("out", "", "write the device config here (default: stdout)")
	wait := fl.Duration("wait", 10*time.Minute, "how long to wait for the binding to be Ready")
	_ = fl.Parse(args)

	if *project == "" || *name == "" || *network == "" {
		return errors.New("enroll needs -project, -name and -network")
	}
	if *gateway == "" {
		*gateway = *network
	}
	pk := strings.ToLower(strings.TrimSpace(*pubkey))
	switch {
	case pk != "" && *keyPath != "":
		return errors.New("use -key or -pubkey, not both")
	case pk == "" && *keyPath == "":
		return errors.New("enroll needs -key or -pubkey")
	case pk == "":
		seed, err := loadOrCreateKey(*keyPath, true)
		if err != nil {
			return err
		}
		pk = publicKeyHex(seed)
	}
	if b, err := hex.DecodeString(pk); err != nil || len(b) != 32 {
		return fmt.Errorf("public key %q is not 32 bytes of hex", pk)
	}

	tok, err := runToken(*tokenCmd)
	if err != nil {
		return err
	}
	c := &apiClient{base: fmt.Sprintf("%s/apis/resourcemanager.miloapis.com/v1alpha1/projects/%s/control-plane/apis/connect.datumapis.com/v1alpha1/namespaces/default", strings.TrimRight(*api, "/"), *project), token: tok}
	ctx := context.Background()

	// Connector: create, or reuse one that already holds this key.
	var conn struct {
		Spec struct {
			PublicKey string `json:"publicKey"`
		} `json:"spec"`
	}
	code, err := c.do(ctx, "GET", "/connectors/"+*name, nil, &conn)
	switch {
	case err != nil:
		return err
	case code == 404:
		body := map[string]any{
			"apiVersion": "connect.datumapis.com/v1alpha1", "kind": "Connector",
			"metadata": map[string]any{"name": *name, "labels": map[string]string{"ha-link.datum.net/managed": "true"}},
			"spec":     map[string]any{"classRef": connectorClass, "publicKey": pk},
		}
		if code, err = c.do(ctx, "POST", "/connectors", body, nil); err != nil || code >= 300 {
			return fmt.Errorf("create Connector %s: HTTP %d %v", *name, code, err)
		}
		fmt.Fprintf(os.Stderr, "created Connector %s\n", *name)
	case code == 200:
		if conn.Spec.PublicKey != pk {
			return fmt.Errorf("Connector %s already exists with another key; pick another -name", *name)
		}
		fmt.Fprintf(os.Stderr, "Connector %s already holds this key\n", *name)
	default:
		return fmt.Errorf("get Connector %s: HTTP %d", *name, code)
	}

	// Binding: one per Connector + gateway, deterministic name.
	sum := sha256.Sum256([]byte(*name + "/" + *gateway))
	binding := "ha-link-" + hex.EncodeToString(sum[:])[:16]
	code, err = c.do(ctx, "GET", "/connectnetworkbindings/"+binding, nil, nil)
	if err != nil {
		return err
	}
	if code == 404 {
		body := map[string]any{
			"apiVersion": "connect.datumapis.com/v1alpha1", "kind": "ConnectNetworkBinding",
			"metadata": map[string]any{"name": binding, "labels": map[string]string{"ha-link.datum.net/managed": "true"}},
			"spec":     map[string]any{"connectorRef": *name, "gatewayRef": *gateway, "networkRef": *network},
		}
		if code, err = c.do(ctx, "POST", "/connectnetworkbindings", body, nil); err != nil || code >= 300 {
			return fmt.Errorf("create ConnectNetworkBinding %s: HTTP %d %v", binding, code, err)
		}
		fmt.Fprintf(os.Stderr, "created ConnectNetworkBinding %s\n", binding)
	}

	// Wait for Ready and read the transport.
	deadline := time.Now().Add(*wait)
	for {
		var b bindingObj
		code, err := c.do(ctx, "GET", "/connectnetworkbindings/"+binding, nil, &b)
		if err != nil || code != 200 {
			return fmt.Errorf("read binding: HTTP %d %v", code, err)
		}
		ready, reason, msg := b.ready()
		if ready && b.Status.Transport.Authority != "" {
			cfg := Config{
				Project: *project, Connector: *name, PublicKey: pk, Network: *network, Gateway: *gateway,
				Binding: binding, Location: b.Status.Location, Authority: b.Status.Transport.Authority,
				VPC: b.Status.Transport.VPCSelector, Prefix: b.Status.NetworkPlan.ExpectedPrefix,
			}
			if p, err := netip.ParsePrefix(cfg.Prefix); err == nil {
				cfg.Address = p.Addr().Next().String()
			}
			out2, _ := json.MarshalIndent(cfg, "", "  ")
			if *out == "" {
				fmt.Println(string(out2))
				return nil
			}
			return os.WriteFile(*out, append(out2, '\n'), 0o600)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("binding %s not Ready after %v: %s: %s", binding, *wait, reason, msg)
		}
		fmt.Fprintf(os.Stderr, "waiting for binding %s: %s: %s\n", binding, reason, msg)
		time.Sleep(10 * time.Second)
	}
}

type bindingObj struct {
	Status struct {
		Conditions []struct {
			Type, Status, Reason, Message string
		} `json:"conditions"`
		Location    string `json:"location"`
		NetworkPlan struct {
			ExpectedPrefix string `json:"expectedPrefix"`
		} `json:"networkPlan"`
		Transport struct {
			Authority   string `json:"authority"`
			VPCSelector string `json:"vpcSelector"`
		} `json:"transport"`
	} `json:"status"`
}

func (b bindingObj) ready() (bool, string, string) {
	for _, c := range b.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == "True", c.Reason, c.Message
		}
	}
	return false, "NoStatus", "no Ready condition yet"
}

func runToken(cmdline string) (string, error) {
	parts := strings.Fields(cmdline)
	if len(parts) == 0 {
		return "", errors.New("empty -token-cmd")
	}
	out, err := exec.Command(parts[0], parts[1:]...).Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", cmdline, err)
	}
	t := strings.TrimSpace(string(out))
	if t == "" {
		return "", fmt.Errorf("%s printed no token", cmdline)
	}
	return t, nil
}

type apiClient struct {
	base, token string
}

func (c *apiClient) do(ctx context.Context, method, path string, body, into any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 && resp.StatusCode != 404 {
		var st struct{ Message string }
		_ = json.Unmarshal(data, &st)
		return resp.StatusCode, fmt.Errorf("%s %s: %s", method, path, st.Message)
	}
	if into != nil && resp.StatusCode == 200 {
		if err := json.Unmarshal(data, into); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}
