package gateway

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"slices"
	"strings"

	"github.com/luminyra/weir/internal/domain/rewrite"
)

// Limits of a multipart upload: the text fields together, and the part
// of a file kept in memory before the rest goes to a temporary file.
const (
	maxFormFields = 1 << 20
	uploadMemory  = 1 << 20
)

// errUpload reports a multipart request weir does not take.
var errUpload = errors.New("upload")

// formField is a text field of a multipart form.
type formField struct{ name, value string }

// upload is a multipart request with one file, such as an audio file to
// transcribe: its text fields in order, and the file kept in memory or,
// past uploadMemory, in a temporary file, so that every attempt can send
// it again without holding a large file in memory.
type upload struct {
	fields []formField
	// field, name and contentType are the file's form field, file name
	// and content type.
	field, name, contentType string
	mem                      []byte
	file                     *os.File
	size                     int64
}

// readUpload reads a multipart/form-data request of at most limit bytes
// with exactly one file. It fails with an *http.MaxBytesError past the
// limit, or with errUpload for a request that is not a form of one file.
func readUpload(w http.ResponseWriter, r *http.Request, limit int64) (*upload, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, errors.Join(errUpload, err)
	}
	u := &upload{}
	fieldBytes := 0
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			u.Close()
			return nil, uploadError(err)
		}
		name := part.FormName()
		if name == "" {
			_ = part.Close()
			continue
		}
		if part.FileName() == "" {
			v, err := io.ReadAll(io.LimitReader(part, int64(maxFormFields-fieldBytes+1)))
			if err != nil {
				u.Close()
				return nil, uploadError(err)
			}
			if fieldBytes += len(v); fieldBytes > maxFormFields {
				u.Close()
				return nil, errors.Join(errUpload, errors.New("the form fields exceed 1 MiB"))
			}
			u.fields = append(u.fields, formField{name, string(v)})
			continue
		}
		if u.field != "" {
			u.Close()
			return nil, errors.Join(errUpload, errors.New("the form has more than one file"))
		}
		u.field, u.name, u.contentType = name, part.FileName(), part.Header.Get("Content-Type")
		if err := u.spool(part); err != nil {
			u.Close()
			return nil, uploadError(err)
		}
	}
	if u.field == "" {
		return nil, errors.Join(errUpload, errors.New("the form has no file"))
	}
	return u, nil
}

// uploadError keeps a request body's size error and marks others as a
// bad upload.
func uploadError(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return err
	}
	return errors.Join(errUpload, err)
}

// spool keeps the file: in memory up to uploadMemory, then in a
// temporary file.
func (u *upload) spool(r io.Reader) error {
	var buf bytes.Buffer
	n, err := io.CopyN(&buf, r, uploadMemory+1)
	if err != nil && err != io.EOF {
		return err
	}
	if n <= uploadMemory {
		u.mem, u.size = buf.Bytes(), n
		return nil
	}
	f, err := os.CreateTemp("", "weir-upload-*")
	if err != nil {
		return err
	}
	u.file = f
	if _, err := f.Write(buf.Bytes()); err != nil {
		return err
	}
	m, err := io.Copy(f, r)
	if err != nil {
		return err
	}
	u.size = n + m
	return nil
}

// Close removes the temporary file.
func (u *upload) Close() {
	if u.file != nil {
		_ = u.file.Close()
		_ = os.Remove(u.file.Name())
		u.file = nil
	}
}

// open returns a reader of the file, independent of any other.
func (u *upload) open() io.Reader {
	if u.file != nil {
		return io.NewSectionReader(u.file, 0, u.size)
	}
	return bytes.NewReader(u.mem)
}

// value returns the last value of a text field, or "".
func (u *upload) value(name string) string {
	for _, v := range slices.Backward(u.fields) {
		if v.name == name {
			return v.value
		}
	}
	return ""
}

// fieldsJSON returns the text fields as a JSON object of strings, with a
// field that repeats as an array of its values, in their order, and
// model replaced, so that rewrite rules can change them.
func (u *upload) fieldsJSON(model string) []byte {
	var obj rewrite.Object
	index := map[string]int{}
	values := map[string][]string{}
	for _, f := range u.fields {
		if f.name == "model" {
			continue
		}
		if _, ok := index[f.name]; !ok {
			index[f.name] = len(obj)
			obj = append(obj, rewrite.Member{Name: f.name})
		}
		values[f.name] = append(values[f.name], f.value)
	}
	m, _ := json.Marshal(model)
	obj = append(rewrite.Object{{Name: "model", Value: m}}, obj...)
	for name, i := range index {
		vs := values[name]
		var v []byte
		if len(vs) == 1 {
			v, _ = json.Marshal(vs[0])
		} else {
			v, _ = json.Marshal(vs)
		}
		obj[i+1].Value = v
	}
	return obj.Encode()
}

// formBody is a multipart body that sends an upload's file after its
// text fields, read from the file as the request goes.
type formBody struct {
	prefix, suffix []byte
	u              *upload
	contentType    string
}

// body builds the multipart body of an upload with the text fields of a
// JSON object, as fieldsJSON makes them and rewrite rules may change
// them: a string is sent as it is, an array as one field per element,
// null not at all, and any other value as its JSON text.
func (u *upload) body(fields []byte) (*formBody, error) {
	obj, err := rewrite.Members(fields)
	if err != nil || obj == nil {
		return nil, errors.New("the form fields are not a JSON object")
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	text := func(v jsontext.Value) string {
		var s string
		if v.Kind() == '"' && json.Unmarshal(v, &s) == nil {
			return s
		}
		return string(v)
	}
	for _, m := range obj {
		switch m.Value.Kind() {
		case 'n':
			continue
		case '[':
			items, err := elements(m.Value)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				if err := mw.WriteField(m.Name, text(it)); err != nil {
					return nil, err
				}
			}
		default:
			if err := mw.WriteField(m.Name, text(m.Value)); err != nil {
				return nil, err
			}
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="`+escapeQuotes(u.field)+`"; filename="`+escapeQuotes(u.name)+`"`)
	ct := u.contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	if _, err := mw.CreatePart(h); err != nil {
		return nil, err
	}
	return &formBody{prefix: bytes.Clone(buf.Bytes()), suffix: []byte("\r\n--" + mw.Boundary() + "--\r\n"), u: u, contentType: mw.FormDataContentType()}, nil
}

// size is the length of the body.
func (b *formBody) size() int64 { return int64(len(b.prefix)) + b.u.size + int64(len(b.suffix)) }

// reader returns a new reader of the body.
func (b *formBody) reader() io.ReadCloser {
	return io.NopCloser(io.MultiReader(bytes.NewReader(b.prefix), b.u.open(), bytes.NewReader(b.suffix)))
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"", "\r", "", "\n", "")

func escapeQuotes(s string) string { return quoteEscaper.Replace(s) }
