package specialist

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/quebragalho-dev/quebragalho-cli/internal/background"
	"github.com/quebragalho-dev/quebragalho-cli/internal/streamjson"
)

func NewOutputTool(manager *background.Manager) *OutputTool {
	return &OutputTool{manager: manager}
}

func NewStopTool(manager *background.Manager) *StopTool {
	return &StopTool{manager: manager}
}

func ParseStream(reader io.Reader) ([]streamjson.Event, error) {
	buffered := bufio.NewReader(reader)
	events := []streamjson.Event{}
	lineNumber := 0
	for {
		raw, readErr := buffered.ReadString('\n')
		if len(raw) > 0 {
			lineNumber++
			if line := strings.TrimSpace(raw); line != "" {
				var event streamjson.Event
				if err := json.Unmarshal([]byte(line), &event); err != nil {
					return nil, fmt.Errorf("parse stream-json line %d: %w", lineNumber, err)
				}
				if event.Type == "" {
					return nil, fmt.Errorf("parse stream-json line %d: type is required", lineNumber)
				}
				events = append(events, event)
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, fmt.Errorf("read stream-json output: %w", readErr)
		}
	}
	return events, nil
}
