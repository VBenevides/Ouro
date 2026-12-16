//go:build linux

package git

import (
	"os"
	"strconv"
	"strings"
)

func processStartIdentity(pid int) string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return ""
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}
