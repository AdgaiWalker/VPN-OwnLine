package assets

import (
	"embed"
)

//go:embed embedded/local-setup.html embedded/local-vault.html embedded/payload.tar.gz
var fs embed.FS

func LocalSetupHTML() []byte {
	b, _ := fs.ReadFile("embedded/local-setup.html")
	return b
}

func LocalVaultHTML() []byte {
	b, _ := fs.ReadFile("embedded/local-vault.html")
	return b
}

func DeployPayloadTarGz() []byte {
	b, _ := fs.ReadFile("embedded/payload.tar.gz")
	return b
}
