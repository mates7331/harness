// Command edit_file is a harness tool. It searches for one occurence of a string
// in a file, if there's less or more than one occurence the command fails
//
// TODO complete documentation
// Contract (same for all harness tools):
//
//	stdin:  {"id":"...","name":"read_file","arguments":{"path":"/abs/path","search":"panic(err)","replace":"return err"}}
//	stdout: {"raw":"edited successfully","summary":"edited successfully","error":"..."}
//	error can be: "found X occurences instead of 1"

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"errors"
)

// defaultLines is how many lines a call returns when it omits "lines".
const defaultLines = 20

type toolCall struct {
	Arguments map[string]any `json:"arguments"`
}

type result struct {
	Raw     string `json:"raw"`
	Summary string `json:"summary"`
	Error   string `json:"error,omitempty"`
}

func main() {
	var call toolCall
	if err := json.NewDecoder(os.Stdin).Decode(&call); err != nil {
		emit(result{Error: "invalid stdin JSON: " + err.Error()})
		return
	}

	// TODO don't repeat
	path, _ := call.Arguments["path"].(string)
	if path == "" {
		emit(result{Error: "missing or empty 'path' argument"})
		return
	}
	
	search, _ := call.Arguments["search"].(string)
	if path == "" {
		emit(result{Error: "missing or empty 'search' argument"})
		return
	}
	
	replace, _ := call.Arguments["search"].(string)
	if path == "" {
		emit(result{Error: "missing or empty 'replace' argument"})
		return
	}

	b, err := os.ReadFile(path)
	if err != nil {
		emit(result{Error: "cannot read: " + err.Error()})
		return
	}

	err, editedString := findAndReplaceOne(string(b), search, replace)
	if err != nil {
		emit(result{Error: err.Error()})
	}
	fmt.Println(editedString)
	res := result{Raw: "edited successfully", Summary: "edited successfully"}
	emit(res)
}

var ErrLessThanOneOccurence = errors.New("found 0 occurences instead of 1")
var ErrMoreThanOneOccurence = errors.New("found more than 1 occurences instead of 1")

func findAndReplaceOne(original, search, replace string) (error, string) {
	// slow algorithm, but it doesn't matter its not the 90s no more
	// the bottleneck will never be in this algorithm
	
	// TODO multi byte characters might break
	
	occurences := 0
	res := ""

	for i := 0; i < len(original); i++ {
		for j := 0; j < len(search); j++ {
			if i+j >= len(original) {
				break
			}
			
			if original[i + j] != search[j] {
				break
			}
			
			if j == (len(search) - 1) {
				first := original[:i]
				last := original[i+j+1:]
				
				res = fmt.Sprintf("%s%s%s", first, replace, last)
				occurences += 1
			}
		}
	}
	
	if occurences != 1 {
		message := fmt.Sprintf("found %d occurences instead of 1", occurences)
		if occurences < 1 {
			return errors.Join(ErrLessThanOneOccurence, errors.New(message)), ""
		} else {
			return errors.Join(ErrMoreThanOneOccurence, errors.New(message)), ""
		}
		return errors.New(message), ""
	}
	
	return nil, res
}

// fileSizeKB reports n bytes rounded to the nearest whole kilobyte.
func fileSizeKB(n int64) string {
	kb := int64(math.Round(float64(n) / 1024))
	return fmt.Sprintf("%d KB", kb)
}

// intArg reads an integer argument from the decoded JSON. encoding/json yields
// float64 for numbers, but int and json.Number are accepted too so the helper
// stays usable if the decoder changes.
func intArg(v any, def int) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return def
}

func emit(r result) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(r)
}
