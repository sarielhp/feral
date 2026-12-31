package email

import (
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
)

// Drafts are rewritten on the next edit. Every part must be accounted for,
// unlike best-effort reading of received mail.
type draftParts struct {
	text    string
	hasText bool
	files   []Attachment
}

func (d *draftParts) read(h mail.Header, body io.Reader, depth int, alternative bool) error {
	if depth > maxMIMEDepth {
		return fmt.Errorf("draft exceeds %d MIME levels", maxMIMEDepth)
	}
	ct := h.Get("Content-Type")
	if ct == "" {
		ct = "text/plain"
	}
	mt, params, err := parseMediaType(ct)
	if err != nil {
		return err
	}
	name := resolveAttachmentFilename(h, mt, params)
	if cd := h.Get("Content-Disposition"); cd != "" {
		kind, _, parseErr := parseMediaType(cd)
		if parseErr != nil {
			return parseErr
		}
		if kind == "attachment" && name == "" {
			return fmt.Errorf("cannot resume unnamed attachment")
		}
	}
	if name == "" && strings.HasPrefix(mt, "multipart/") {
		return d.multipart(body, params["boundary"], depth, mt == "multipart/alternative")
	}
	data, err := readDraftData(body, h.Get("Content-Transfer-Encoding"), maxAttachmentBytes)
	if err != nil {
		return fmt.Errorf("decoding %s %q: %w", mt, name, err)
	}
	switch {
	case name != "":
		d.files = append(d.files, Attachment{Filename: name, ContentType: mt, Data: data})
	case mt == "text/plain" && !d.hasText:
		d.text, d.hasText = string(TextToUTF8(data, ct)), true
	case mt == "text/html" && alternative:
		// An alternative is represented by its plain rendition.
	default:
		return fmt.Errorf("cannot resume additional or unsupported body part %s", mt)
	}
	return nil
}

func (d *draftParts) multipart(body io.Reader, boundary string, depth int, alternative bool) error {
	if boundary == "" {
		return fmt.Errorf("missing draft MIME boundary")
	}
	before := d.hasText
	r := multipart.NewReader(body, boundary)
	for {
		p, err := r.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if err := d.read(mail.Header(p.Header), p, depth+1, alternative); err != nil {
			return err
		}
	}
	if alternative && before == d.hasText {
		return fmt.Errorf("draft alternative lacks a plain body")
	}
	return nil
}

// Apply the size limit to decoded bytes, detecting overflow instead of
// treating a truncated stream as a complete attachment.
func readDraftData(body io.Reader, encoding string, limit int64) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "", "7bit", "8bit", "binary":
	default:
		return nil, fmt.Errorf("unsupported draft encoding %q", encoding)
	}
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("draft part exceeds %d bytes", limit)
	}
	return data, nil
}
