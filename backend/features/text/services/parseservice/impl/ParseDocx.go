package impl

import (
	"errors"
	"net/http"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/text/docx"
	"github.com/SgtFlame/foundation/backend/features/text/services/parseservice"
)

func (s *service) ParseDocx(args parseservice.ParseDocxArgs) parseservice.ParseDocxResponse {
	resource := authz.Tenant(args.Principal)
	if err := authz.Check(args.Context(), args.Principal, parseservice.Action, resource).Err(parseservice.Action, resource); err != nil {
		return parseservice.ParseDocxResponse{Common: *args.Fail(authz.Status, err)}
	}
	content, name := args.Content, ""
	if args.File != "" {
		b, n, fail := s.read(args.ServiceArgs, args.File)
		if fail != nil {
			return parseservice.ParseDocxResponse{Common: *fail}
		}
		content, name = b, n
	}
	if len(content) > docx.MaxBytes {
		return parseservice.ParseDocxResponse{Common: *args.Fail(http.StatusRequestEntityTooLarge, log.Code("file_too_large").Errorf("the Word document is more than the %d bytes a parse reads", docx.MaxBytes))}
	}
	read := s.docx()
	if read == nil {
		return parseservice.ParseDocxResponse{Common: *args.Fail(http.StatusServiceUnavailable, log.Code("docx_unavailable").New("Word documents cannot be read here"))}
	}
	res, err := read(args.Context(), content)
	if err != nil {
		status := uint16(http.StatusBadRequest)
		code := "docx_unreadable"
		if errors.Is(err, docx.ErrTooLarge) {
			status, code = http.StatusRequestEntityTooLarge, "file_too_large"
		}
		return parseservice.ParseDocxResponse{Common: *args.Fail(status, log.Code(code).New(err.Error()))}
	}
	comments := make([]parseservice.DocxComment, len(res.Comments))
	for i, c := range res.Comments {
		comments[i] = parseservice.DocxComment{Author: c.Author, Date: c.Date, Text: c.Text, Quote: c.Quote}
	}
	return parseservice.ParseDocxResponse{Common: features.OK(), File: res.File, Title: res.Title, Comments: comments, Warnings: res.Warnings, Name: name}
}
