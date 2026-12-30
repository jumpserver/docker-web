package main

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const tlcpDirectory = siteTLS + "/tlcp"

// Source names and generation format match installer/scripts/gateway_certificates.py.
var gmSources = []string{"server.crt", "server.key", "server_enc.chain.crt", "server_enc.key"}
var gmNames = []string{"sign.crt", "sign.key", "enc.crt", "enc.key"}

func gmBundle(dir string) ([][]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := make([][]byte, len(gmSources))
	missing := 0
	for i, name := range gmSources {
		data, err := siteFile(root, name)
		if errors.Is(err, os.ErrNotExist) {
			missing++
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("empty GM/T file %s", name)
		}
		files[i] = data
	}
	if missing == len(files) {
		return nil, nil
	}
	if missing != 0 {
		return nil, errors.New("GM/T needs both certificate/key pairs")
	}
	// Only ignore the exact legacy test leaves together. Never mix them with a real identity.
	examples := 0
	for i, fp := range []string{
		"63461a5e8c43e5e8a342bd1e77a4a8711616dfc05fa7e692353e34a93f02cccc",
		"e05e8c4e762fcfb93833466d2efab68a73b182a8cc3d46dafa047c048b12eb77",
	} {
		block, _ := pem.Decode(files[2*i])
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, errors.New("invalid GM/T certificate")
		}
		if fmt.Sprintf("%x", sha256.Sum256(block.Bytes)) == fp {
			examples++
		}
	}
	if examples == 2 {
		return nil, nil
	}
	if examples != 0 {
		return nil, errors.New("cannot mix demo and site GM/T credentials")
	}
	return files, nil
}

// JDMC discovers capability from the running daemon, not the installed version
// or the presence of an executable shared with the NGINX engine.
func tlcpStatus() error {
	if os.Getenv("JMS_WEB_ENGINE") != "jumpgate" || os.Getenv("JUMPGATE_TLCP_DIR") != tlcpDirectory || setting("HTTPS_PORT", "0") == "0" {
		return errors.New("managed TLCP requires a JumpGate HTTPS listener")
	}
	output, err := ctl(nil, "topology")
	if err != nil {
		return err
	}
	var graph struct {
		Nodes []struct {
			Kind       string `json:"kind"`
			TLS        bool   `json:"tls"`
			Configured bool   `json:"certificate_configured"`
			Capable    bool   `json:"tlcp_capable"`
			Active     bool   `json:"tlcp"`
			Managed    bool   `json:"tlcp_managed"`
		} `json:"nodes"`
	}
	if err = json.Unmarshal(output, &graph); err != nil {
		return err
	}
	for _, n := range graph.Nodes {
		if n.Kind == "listener" && n.TLS && n.Configured && n.Capable {
			if n.Active && !n.Managed {
				fmt.Println("gateway")
			} else if n.Managed {
				fmt.Println("managed")
			} else {
				fmt.Println("ready")
			}
			return nil
		}
	}
	return errors.New("no TLCP-capable HTTPS listener")
}

func prepareTLCP() (old, next string, err error) {
	bundle, err := gmBundle("/run/jdmc-site/gm")
	if err != nil {
		return "", "", err
	}
	old, err = os.Readlink(controlTLS + "/tlcp")
	if errors.Is(err, os.ErrNotExist) {
		old = ""
	} else if err != nil || !validGeneration.MatchString(old) {
		return "", "", errors.New("invalid managed TLCP generation")
	}
	if bundle == nil {
		if old != "" {
			return "", "", errors.New("managed GM/T files missing, restore the four files before reloading")
		}
		return "", "", nil
	}
	if os.Getenv("JUMPGATE_TLCP_DIR") != tlcpDirectory || setting("HTTPS_PORT", "0") == "0" {
		return "", "", errors.New("managed GM/T requires JumpGate HTTPS and an updated installer")
	}
	next, err = stageFiles(controlTLS, gmNames, bundle)
	if err != nil {
		return "", "", err
	}
	if next != old {
		// This process handles one control command. Only its validation child
		// sees the candidate directory. The running daemon still uses the old symlink.
		if err = os.Setenv("JUMPGATE_TLCP_DIR", filepath.Join(siteTLS, next)); err != nil {
			return "", "", err
		}
		if _, err = subprocess("/usr/local/bin/jumpgate", []string{"check", configPath}, nil); err != nil {
			return "", "", fmt.Errorf("candidate GM/T identity rejected: %w", err)
		}
	}
	return old, next, nil
}
