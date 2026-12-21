package sshkit

import (
	"context"
	"fmt"
	"io/fs"
)

// The standalone agent build embeds the matching Linux control plane. Normal
// GUI builds retain their existing release downloader. No local path or URL
// from a model can override the binary selected here.
var bundledServers fs.FS

func HasBundledServers() bool { return bundledServers != nil }

func uploadBundledServer(ctx context.Context, cli *Client, dir, arch string) error {
	if bundledServers == nil {
		return nil
	}
	if arch != "amd64" && arch != "arm64" {
		return fmt.Errorf("unsupported Linux architecture")
	}
	name := "ownlined-linux-" + arch
	binary, err := fs.ReadFile(bundledServers, "agentbin/"+name)
	if err != nil || len(binary) == 0 {
		return fmt.Errorf("missing bundled control plane")
	}
	res, err := cli.Run(ctx, "mkdir -p "+ShellQuote(dir+"/packages"), nil, nil)
	if err != nil || res.ExitCode != 0 {
		return fmt.Errorf("cannot prepare server bundle")
	}
	_, err = cli.UploadVerified(ctx, dir+"/packages/"+name, binary)
	return err
}
