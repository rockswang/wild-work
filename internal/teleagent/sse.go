package teleagent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"wild-work/internal/upstream"
)

// Stream 逐帧转发上游 SSE（标准 OpenAI 形状），并回填客户端请求的完整模型名
// （上游只回裸名 `chat-pro`，客户端看到 `teleagent/chat-pro` 才是同一模型；R14/R52）。
func (c *Client) Stream(w http.ResponseWriter, r io.Reader, model string) (map[string]any, error) {
	var usage map[string]any
	err := upstream.StreamCapture(w, rewriteModelReader(r, model), func(u map[string]any) { usage = u })
	return usage, err
}

// Aggregate 非流式：上游可能回普通 JSON，也可能无视 stream:false 仍回 SSE。
func (c *Client) Aggregate(r io.Reader, model string) (map[string]any, error) {
	br := bufio.NewReader(r)
	for {
		b, err := br.Peek(1)
		if err != nil {
			return nil, err
		}
		if b[0] == ' ' || b[0] == '\t' || b[0] == '\r' || b[0] == '\n' {
			_, _ = br.ReadByte()
			continue
		}
		if b[0] == '{' {
			var resp map[string]any
			if err := json.NewDecoder(br).Decode(&resp); err != nil {
				return nil, err
			}
			if model != "" {
				resp["model"] = model
			}
			return resp, nil
		}
		break
	}
	resp, err := upstream.Aggregate(br)
	if err != nil {
		return nil, err
	}
	if model != "" {
		resp["model"] = model
	}
	return resp, nil
}

// rewriteModelReader 把 SSE 每一行里的 `"model":"…"` 换成客户端请求的全串。
// 与 modelscope 渠道同款实现（渠道包之间刻意不共享，R58/R111）。
func rewriteModelReader(r io.Reader, model string) io.Reader {
	if model == "" {
		return r
	}
	return &modelRewriter{src: bufio.NewReaderSize(r, 64*1024), model: model}
}

type modelRewriter struct {
	src     *bufio.Reader
	pending []byte
	model   string
}

func (m *modelRewriter) Read(p []byte) (int, error) {
	for len(m.pending) == 0 {
		line, err := m.src.ReadBytes('\n')
		if len(line) > 0 {
			m.pending = rewriteModelLine(line, m.model)
		}
		if err != nil {
			if len(m.pending) == 0 {
				return 0, err
			}
			break
		}
	}
	n := copy(p, m.pending)
	m.pending = m.pending[n:]
	return n, nil
}

func rewriteModelLine(line []byte, model string) []byte {
	needle := []byte(`"model"`)
	out := make([]byte, 0, len(line)+len(model))
	rest := line
	for {
		i := bytes.Index(rest, needle)
		if i < 0 {
			return append(out, rest...)
		}
		j := i + len(needle)
		k := j
		for k < len(rest) && (rest[k] == ' ' || rest[k] == '\t') {
			k++
		}
		if k >= len(rest) || rest[k] != ':' {
			out = append(out, rest[:j]...)
			rest = rest[j:]
			continue
		}
		k++
		for k < len(rest) && (rest[k] == ' ' || rest[k] == '\t') {
			k++
		}
		if k >= len(rest) || rest[k] != '"' {
			out = append(out, rest[:j]...)
			rest = rest[j:]
			continue
		}
		end := bytes.IndexByte(rest[k+1:], '"')
		if end < 0 {
			out = append(out, rest[:j]...)
			rest = rest[j:]
			continue
		}
		end += k + 1
		out = append(out, rest[:k+1]...)
		out = append(out, model...)
		out = append(out, '"')
		rest = rest[end+1:]
	}
}
