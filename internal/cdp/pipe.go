package cdp

import (
	"bufio"
	"io"
)

func Pipe(r io.ReadCloser, w io.WriteCloser) Transport {
	return &pipe{r: bufio.NewReaderSize(r, 1<<16), rc: r, w: w}
}

type pipe struct {
	r  *bufio.Reader
	rc io.ReadCloser
	w  io.WriteCloser
}

func (p *pipe) Read() ([]byte, error) {
	data, err := p.r.ReadBytes(0)
	if err != nil {
		return nil, err
	}
	return data[:len(data)-1], nil
}

func (p *pipe) Write(msg []byte) error {
	buf := make([]byte, len(msg)+1)
	copy(buf, msg)
	_, err := p.w.Write(buf)
	return err
}

func (p *pipe) Close() error {
	werr := p.w.Close()
	rerr := p.rc.Close()
	if werr != nil {
		return werr
	}
	return rerr
}
