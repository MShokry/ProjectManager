package extract

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"path"
	"strings"

	"golang.org/x/net/html/charset"
)

type mimeExtraction struct {
	decoded        int64
	output         int
	remainingParts int
	skipped        []string
}

func mail(ctx context.Context, data []byte) (Result, error) {
	state := mimeExtraction{decoded: maxText, output: maxText, remainingParts: 2000}
	out, err := state.message(ctx, bytes.NewReader(data), 0)
	if err != nil {
		return Result{}, err
	}
	if n := len(state.skipped); n != 0 {
		label := "attachments"
		if n == 1 {
			label = "attachment"
		}
		out.warn(fmt.Sprintf("%d %s not read: %s", n, label, strings.Join(state.skipped, ", ")))
	}
	return out, nil
}

func (s *mimeExtraction) message(ctx context.Context, r io.Reader, depth int) (Result, error) {
	m, err := netmail.ReadMessage(contextReader{ctx, r})
	if err != nil {
		return Result{}, err
	}
	if len(m.Header) == 0 {
		return Result{}, errors.New("e-mail has no headers")
	}
	words := mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
	meta := make(map[string]string, 4)
	var headers []string
	for _, name := range []string{"From", "To", "Date", "Subject"} {
		value := m.Header.Get(name)
		if decoded, err := words.DecodeHeader(value); err == nil {
			value = decoded
		}
		meta[strings.ToLower(name)] = value
		if value != "" {
			s.output -= len(name) + len(value) + 3
			headers = append(headers, name+": "+value)
		}
	}
	s.output -= len(meta["subject"])
	if s.output < 0 {
		return Result{}, errors.New("e-mail exceeds text limit")
	}
	out := Result{Meta: jsonMeta(meta)}
	if len(headers) > 0 {
		out.Parts = append(out.Parts, Part{Locator: "headers", Heading: meta["subject"], Text: strings.Join(headers, "\n")})
	}
	body, err := s.body(ctx, textproto.MIMEHeader(m.Header), m.Body, depth)
	out.Parts = append(out.Parts, body.Parts...)
	if body.Warning != "" {
		out.warn(body.Warning)
	}
	return out, err
}

func (s *mimeExtraction) body(ctx context.Context, h textproto.MIMEHeader, r io.Reader, depth int) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	s.remainingParts--
	if s.remainingParts < 0 {
		return Result{}, errors.New("too many MIME parts")
	}
	contentType := h.Get("Content-Type")
	if contentType == "" {
		contentType = "text/plain"
	}
	kind, params, typeErr := mime.ParseMediaType(contentType)
	disp, names, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	name := names["filename"]
	if name == "" {
		name = params["name"]
	}
	if decoded, err := (&mime.WordDecoder{CharsetReader: charset.NewReaderLabel}).DecodeHeader(name); err == nil {
		name = decoded
	}
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 127 {
			return ' '
		}
		return r
	}, name))
	attachment := name != "" || disp == "attachment" || kind == "message/rfc822" ||
		typeErr == nil && !strings.HasPrefix(kind, "multipart/") && kind != "text/plain" && kind != "text/html"
	label := name
	if label == "" {
		label = kind
	}
	if label == "" {
		label = "unnamed attachment"
	}
	outputBefore := s.output
	fail := func(err error) (Result, error) {
		if !attachment {
			return Result{}, err
		}
		s.output = outputBefore
		s.skipped = append(s.skipped, label)
		return Result{}, nil
	}
	if depth > 16 {
		return fail(errors.New("e-mail MIME nesting exceeds limit"))
	}
	if typeErr != nil {
		return fail(typeErr)
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "", "7bit", "8bit", "binary":
	default:
		return fail(errors.New("unsupported MIME transfer encoding"))
	}
	if strings.HasPrefix(kind, "multipart/") {
		if params["boundary"] == "" {
			return fail(errors.New("MIME boundary is missing"))
		}
		reader := multipart.NewReader(contextReader{ctx, r}, params["boundary"])
		var out Result
		for {
			part, err := reader.NextRawPart()
			if err == io.EOF {
				return out, nil
			}
			if err != nil {
				return fail(err)
			}
			pieces, err := s.body(ctx, part.Header, part, depth+1)
			if err != nil {
				return fail(err)
			}
			out.Parts = append(out.Parts, pieces.Parts...)
			if pieces.Warning != "" {
				out.warn(pieces.Warning)
			}
		}
	}
	if kind == "message/rfc822" {
		raw, err := s.read(ctx, r)
		if err != nil {
			return fail(err)
		}
		out, err := s.message(ctx, bytes.NewReader(raw), depth+1)
		if err != nil {
			return fail(err)
		}
		prefix := "forwarded message"
		if name != "" {
			prefix = "attachment " + name
		}
		prefixParts(out.Parts, prefix)
		return out, nil
	}

	ext := strings.ToLower(path.Ext(name))
	if ext == "" {
		ext = mailExtension(kind)
	}
	switch ext {
	case ".txt", ".html", ".htm", ".csv", ".docx", ".xlsx", ".pptx", ".eml":
	default:
		// PDF extraction is isolated in a path-based worker, and OCR also needs
		// a file. Keep MIME attachments in memory and report those limitations.
		return fail(errors.New("unsupported e-mail attachment"))
	}
	raw, err := s.read(ctx, r)
	if err != nil {
		return fail(err)
	}
	if ext == ".eml" {
		out, err := s.message(ctx, bytes.NewReader(raw), depth+1)
		if err != nil {
			return fail(err)
		}
		prefixParts(out.Parts, "attachment "+label)
		return out, nil
	}
	if strings.HasPrefix(kind, "text/") && params["charset"] != "" {
		decoded, err := charset.NewReaderLabel(params["charset"], bytes.NewReader(raw))
		if err != nil {
			return fail(err)
		}
		raw, err = readBounded(ctx, decoded, maxText)
		if err != nil {
			return fail(err)
		}
	}
	out, err := extractAttachment(ctx, raw, ext)
	if err != nil {
		return fail(err)
	}
	for _, part := range out.Parts {
		s.output -= len(part.Heading) + len(part.Text)
		for _, row := range part.Rows {
			for _, cell := range row {
				s.output -= len(cell) + 1
			}
		}
	}
	if s.output < 0 {
		return fail(errors.New("e-mail exceeds text limit"))
	}
	if attachment {
		prefix := "attachment " + label
		prefixParts(out.Parts, prefix)
		if out.Warning != "" {
			out.Warning = prefix + ": " + out.Warning
		}
	} else {
		prefixParts(out.Parts, "body")
	}
	return out, nil
}

func (s *mimeExtraction) read(ctx context.Context, r io.Reader) ([]byte, error) {
	raw, err := readBounded(ctx, r, s.decoded)
	if err == nil {
		s.decoded -= int64(len(raw))
	}
	return raw, err
}

func mailExtension(kind string) string {
	switch kind {
	case "text/plain":
		return ".txt"
	case "text/html":
		return ".html"
	case "text/csv":
		return ".csv"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return ".docx"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return ".xlsx"
	case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return ".pptx"
	}
	return ""
}

func extractAttachment(ctx context.Context, raw []byte, ext string) (out Result, err error) {
	defer func() {
		if recover() != nil {
			out, err = Result{}, errors.New("malformed e-mail attachment")
		}
	}()
	switch ext {
	case ".docx", ".xlsx", ".pptx":
		out, err = office(ctx, bytes.NewReader(raw), int64(len(raw)), ext)
	default:
		out, err = extractText(ctx, bytes.NewReader(raw), ext)
	}
	if err == nil {
		err = checkResult(out)
	}
	return out, err
}

func prefixParts(parts []Part, prefix string) {
	for i := range parts {
		if parts[i].Locator == "part 1" {
			parts[i].Locator = prefix
		} else {
			parts[i].Locator = prefix + " " + parts[i].Locator
		}
	}
}
