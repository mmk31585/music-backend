package importcmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidateExternalURL(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		wantErr bool
	}{
		{name: "valid https", rawURL: "https://example.com/track.mp3", wantErr: false},
		{name: "valid http", rawURL: "http://archive.org/download/song.mp3", wantErr: false},
		{name: "empty", rawURL: "", wantErr: true},
		{name: "file scheme", rawURL: "file:///etc/passwd", wantErr: true},
		{name: "ftp scheme", rawURL: "ftp://example.com/a.mp3", wantErr: true},
		{name: "localhost", rawURL: "http://localhost:8080/api/v1/health", wantErr: true},
		{name: "dot local", rawURL: "http://printer.local/audio", wantErr: true},
		{name: "dot internal", rawURL: "http://metadata.google.internal/", wantErr: true},
		{name: "loopback v4", rawURL: "http://127.0.0.1:8080/", wantErr: true},
		{name: "loopback v6", rawURL: "http://[::1]:8080/", wantErr: true},
		{name: "aws metadata", rawURL: "http://169.254.169.254/latest/meta-data/", wantErr: true},
		{name: "private 10/8", rawURL: "http://10.0.0.5/internal", wantErr: true},
		{name: "private 192.168/16", rawURL: "http://192.168.1.1/router", wantErr: true},
		{name: "private 172.16/12", rawURL: "http://172.16.0.1/admin", wantErr: true},
		{name: "unspecified", rawURL: "http://0.0.0.0:8080/", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateExternalURL(tc.rawURL)
			if tc.wantErr {
				assert.ErrorIs(t, err, ErrUnsafeImportURL)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
