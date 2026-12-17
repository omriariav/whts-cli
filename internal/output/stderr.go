package output

import (
	"bytes"
	"encoding/json"
	"io"
)

// Notice codes. A notice reports something on a run that still succeeds.
const (
	NoticeTruncated Code = "truncated"
)

// Notice is metadata-only information for stderr on a successful run. Like
// Error, it carries only a code, a constant message and safe details.
type Notice struct {
	code    Code
	msg     constText
	details []Detail
}

// NewNotice returns a Notice with a constant message.
func NewNotice(code Code, msg constText, details ...Detail) Notice {
	return Notice{code: code, msg: msg, details: details}
}

// CleanupNotice is printed when cleanup failed alongside another error.
var CleanupNotice = NewNotice(CodeCleanupFailed,
	"a private temporary copy of the database may remain; the next whts run removes it")

// Truncated is the notice for a jsonl or text listing cut by --max.
func Truncated(max int64) Notice {
	return NewNotice(NoticeTruncated, "output stopped at --max; more items exist", Num("max", max))
}

type errorBody struct {
	Code     Code           `json:"code"`
	ExitCode *int           `json:"exit_code,omitempty"`
	Message  string         `json:"message"`
	Hint     string         `json:"hint,omitempty"`
	Details  map[string]any `json:"details,omitempty"`
}

// WriteError prints e to w (stderr): one JSON line for the json and jsonl
// formats, "whts: code: message" plus a hint line for text. Only the code,
// the constant message, the fixed hint and the details are printed.
func WriteError(w io.Writer, f Format, e *Error) {
	if f == Text {
		var b bytes.Buffer
		b.WriteString("whts: ")
		b.WriteString(e.Error())
		b.WriteByte('\n')
		if h := e.Hint(); h != "" {
			b.WriteString("hint: ")
			b.WriteString(h)
			b.WriteByte('\n')
		}
		_, _ = w.Write(b.Bytes())
		return
	}
	exit := e.ExitCode()
	writeJSONLine(w, "error", errorBody{
		Code: e.code, ExitCode: &exit, Message: string(e.msg), Hint: e.Hint(),
		Details: detailMap(e.details),
	})
}

// WriteNotice prints n to w (stderr) in the same shapes as WriteError.
func WriteNotice(w io.Writer, f Format, n Notice) {
	if f == Text {
		e := Error{code: n.code, msg: n.msg, details: n.details}
		_, _ = io.WriteString(w, "whts: notice: "+e.Error()+"\n")
		return
	}
	writeJSONLine(w, "notice", errorBody{Code: n.code, Message: string(n.msg), Details: detailMap(n.details)})
}

func detailMap(ds []Detail) map[string]any {
	if len(ds) == 0 {
		return nil
	}
	m := make(map[string]any, len(ds))
	for _, d := range ds {
		if d.isNum {
			m[string(d.key)] = d.num
		} else {
			m[string(d.key)] = string(d.text)
		}
	}
	return m
}

func writeJSONLine(w io.Writer, key string, body errorBody) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]errorBody{key: body}); err != nil {
		b.Reset()
		b.WriteString(`{"error":{"code":"internal","exit_code":1,"message":"cannot encode error"}}` + "\n")
	}
	// Nothing useful can be done if stderr is gone.
	_, _ = w.Write(b.Bytes())
}
