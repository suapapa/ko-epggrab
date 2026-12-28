package socket

import (
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

// SendFile streams the XMLTV file at xmlPath to the Unix Domain Socket at sockPath.
func SendFile(sockPath, xmlPath string) error {
	conn, err := net.DialTimeout("unix", sockPath, 10*time.Second)
	if err != nil {
		return fmt.Errorf("dial unix socket %s: %w", sockPath, err)
	}
	defer conn.Close()

	f, err := os.Open(xmlPath)
	if err != nil {
		return fmt.Errorf("open xmltv file %s: %w", xmlPath, err)
	}
	defer f.Close()

	if _, err := io.Copy(conn, f); err != nil {
		return fmt.Errorf("send xmltv to socket: %w", err)
	}
	return nil
}
