// Command cleanhtml shows what utils.CleanVolunteerHTML would change in a set of community descriptions,
// so the cleaning can be checked against real ones before it goes live. It reads a JSON array of
// {"id": ..., "description": ...} on stdin and writes one JSON line for each description the cleaning
// changes, with the text before and after. Nothing is written to any database.
//
//	go run ./cmd/cleanhtml < descriptions.json
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/freegle/iznik-server-go/utils"
)

type row struct {
	ID          uint64 `json:"id"`
	Description string `json:"description"`
}

func main() {
	var rows []row
	if err := json.NewDecoder(os.Stdin).Decode(&rows); err != nil {
		fmt.Fprintln(os.Stderr, "cannot read the descriptions:", err)
		os.Exit(1)
	}
	changed := 0
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false)
	for _, r := range rows {
		after := utils.CleanVolunteerHTML(r.Description)
		if strings.Join(strings.Fields(after), " ") == strings.Join(strings.Fields(r.Description), " ") {
			continue
		}
		changed++
		_ = out.Encode(map[string]interface{}{"id": r.ID, "before": r.Description, "after": after})
	}
	fmt.Fprintf(os.Stderr, "%d of %d descriptions changed\n", changed, len(rows))
}
