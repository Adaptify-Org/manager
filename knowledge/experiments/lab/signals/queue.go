// Compare in-memory queues and verify one signal in a disposable runtime.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"manager/internal/inbox"
)

type trial struct {
	Count    int             `json:"count"`
	Messages []inbox.Message `json:"messages"`
}
type observation struct {
	Pending    int      `json:"pending"`
	Ready      int      `json:"ready"`
	Urgent     int      `json:"urgent"`
	Duplicates int      `json:"duplicates"`
	IDs        []string `json:"ids"`
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func main() {
	var request struct {
		Trials  []trial       `json:"trials"`
		Pointer inbox.Message `json:"pointer"`
	}
	must(json.NewDecoder(os.Stdin).Decode(&request))
	traces := request.Trials
	results := make([]observation, 0, len(traces))
	for _, t := range traces {
		var q inbox.Queue
		must(q.SetWatch(inbox.Watch{Topic: "knowledge", Count: t.Count}))
		now := time.Unix(100, 0)
		o := observation{IDs: []string{}}
		for _, m := range t.Messages {
			dup, err := q.Notify(m, now)
			must(err)
			if dup {
				o.Duplicates++
			}
		}
		status, items := q.Inspect(now, false)
		o.Pending, o.Ready, o.Urgent = status.Pending, status.Ready, status.Urgent
		for _, m := range items {
			o.IDs = append(o.IDs, m.ID)
		}
		results = append(results, o)
	}
	data, err := json.Marshal(map[string]any{"rows": results, "wake": wake(request.Pointer)})
	must(err)
	fmt.Println(string(data))
}
