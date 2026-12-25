package extract

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"net/textproto"
	"strings"

	"golang.org/x/net/html/charset"
)

func mail(ctx context.Context, data []byte) (Result, error) {
	m, err := netmail.ReadMessage(bytes.NewReader(data))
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
			headers = append(headers, name+": "+value)
		}
	}
	budget := maxText
	result, err := mailBody(ctx, textproto.MIMEHeader(m.Header), m.Body, 0, &budget)
	if err != nil {
		return Result{}, err
	}
	out := Result{Meta: jsonMeta(meta)}
	if len(headers) > 0 {
		out.Parts = append(out.Parts, Part{Locator: "headers", Heading: meta["subject"], Text: strings.Join(headers, "\n")})
	}
	out.Parts = append(out.Parts, result...)
	return out, nil
}

func mailBody(ctx context.Context, h textproto.MIMEHeader, r io.Reader, depth int, budget *int) ([]Part, error) {
	if depth > 16 {
		return nil, errors.New("e-mail MIME nesting exceeds limit")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if disp, _, _ := mime.ParseMediaType(h.Get("Content-Disposition")); disp == "attachment" {
		return nil, nil
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		if h.Get("Content-Type") != "" {
			return nil, err
		}
		kind = "text/plain"
	}
	if strings.HasPrefix(kind, "multipart/") {
		if params["boundary"] == "" {
			return nil, errors.New("MIME boundary is missing")
		}
		reader := multipart.NewReader(contextReader{ctx, r}, params["boundary"])
		var result, alternative []Part
		for n := 0; n < 2000; n++ {
			part, err := reader.NextRawPart()
			if err == io.EOF {
				if kind == "multipart/alternative" && len(result) == 0 {
					return alternative, nil
				}
				return result, nil
			}
			if err != nil {
				return nil, err
			}
			pieces, err := mailBody(ctx, part.Header, part, depth+1, budget)
			if err != nil {
				return nil, err
			}
			if kind == "multipart/alternative" {
				partType, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))
				if partType == "" || partType == "text/plain" {
					if len(pieces) != 0 {
						result = pieces
					}
				} else if len(pieces) != 0 {
					alternative = pieces
				}
			} else {
				result = append(result, pieces...)
			}
		}
		return nil, errors.New("too many MIME parts")
	}
	if kind != "text/plain" && kind != "text/html" {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Transfer-Encoding"))) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	}
	var text string
	if label := params["charset"]; label != "" {
		r, err = charset.NewReaderLabel(label, r)
		if err != nil {
			return nil, err
		}
		b, err := readBounded(ctx, r, int64(*budget))
		if err != nil {
			return nil, err
		}
		text = string(b)
	} else {
		b, err := readBounded(ctx, r, int64(*budget))
		if err != nil {
			return nil, err
		}
		text, err = decodeText(b)
		if err != nil {
			return nil, err
		}
	}
	*budget -= len(text)
	if *budget < 0 {
		return nil, errors.New("e-mail exceeds text limit")
	}
	if kind == "text/html" {
		result, err := htmlParts(ctx, text)
		return result.Parts, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	return []Part{{Locator: "body", Text: text}}, nil
}
