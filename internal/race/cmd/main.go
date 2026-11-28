// Command race prints how the same stream of jobs fares on fixed runners, on
// k3s with ARC and on pumasi (package race), and with -out writes the film's
// run (fixed runners and pumasi) as JSON.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/midagedev/pumasi/internal/race"
)

func main() {
	out := flag.String("out", "", "write the film scenario's runs, frame by frame, to this JSON file")
	flag.Parse()
	r := race.Run(race.Film)
	fmt.Print(r.Table())
	fmt.Println()
	fmt.Print(race.Sweep())
	fmt.Println()
	fmt.Print(race.IdleTable())
	fmt.Println()
	fmt.Print(race.ETATable())
	fmt.Println()
	fmt.Print(race.DriftTable())
	fmt.Println()
	fmt.Print(race.LabTable())
	fmt.Println()
	fmt.Print(race.CompareTable())
	if *out != "" {
		b, err := json.Marshal(r)
		if err == nil {
			err = os.WriteFile(*out, b, 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
