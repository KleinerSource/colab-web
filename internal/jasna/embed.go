package jasna

import (
	"embed"
	"strings"
)

//go:embed assets/*
var embeddedAssets embed.FS

// AssetNames lists the embedded jasna-colab files bundled into the binary.
var AssetNames = []string{
	"jasna.sh",
	"download.sh",
	"upload.sh",
	"jasna.conf",
	"drive.conf",
}

// ReadAsset returns the normalized LF script/config text from embedded assets.
func ReadAsset(name string) (string, error) {
	data, err := embeddedAssets.ReadFile("assets/" + name)
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n"), nil
}
