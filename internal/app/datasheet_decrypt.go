package app

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// Many LCSC datasheets carry an owner password only (printing/copy
// restrictions) with AES-256 (V5/R6) encryption. The text parser only handles
// RC4/AES-128 (V≤4), so such files failed with "256-bit encryption key" (#467).
// They open with an empty user password; pdfcpu removes the encryption so the
// normal text path can read the result. A file that really needs a password to
// open still fails, with a message that says so.

const datasheetDecryptTimeout = 60 * time.Second

// isPDFEncryptionError reports whether err came from the text parser rejecting
// the file's encryption scheme (not from a malformed or truncated file).
func isPDFEncryptionError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, marker := range []string{"encryption key", "encryption version", "encryption revision", "encryption filter", "encrypted PDF"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// decryptDatasheetPDF returns an unencrypted copy of body, opened with the empty
// user password. It never touches pdfcpu's on-disk configuration.
func decryptDatasheetPDF(body []byte) ([]byte, error) {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		return nil, fmt.Errorf("prepare PDF decryption: %w", err)
	}
	conf.UserPW = ""
	conf.OwnerPW = ""
	ctx, cancel := context.WithTimeout(context.Background(), datasheetDecryptTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := api.Decrypt(ctx, bytes.NewReader(body), &out, conf); err != nil {
		low := strings.ToLower(err.Error())
		if strings.Contains(low, "password") || strings.Contains(low, "credentials") {
			return nil, fmt.Errorf("the PDF needs a password to open; open datasheetUrl in a browser instead (%v)", err)
		}
		return nil, fmt.Errorf("cannot decrypt the PDF: %w", err)
	}
	return out.Bytes(), nil
}
