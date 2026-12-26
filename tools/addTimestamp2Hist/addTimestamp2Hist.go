/*
Command addTimestamp2Hist adds timestamps to an untimestamped
bash history file. You may choose the starting date as X months
before now. Then the utility will add timestamps at equal
intervals for every line in history.

	$ addTimestamp2Hist -f ~/.bash_history -since 24 -write

Without -write it prints the result. With it, it keeps the original
next to the file, with .bak-DATE added to its name.
*/
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/andmarios/bashistdb/tools/addTimestamp2Hist/timestamp"
)

var home, _ = os.UserHomeDir()

var (
	historyFile = flag.String("f", home+"/.bash_history", "file to process")
	duration    = flag.Int("since", 3, "span timestamps in equal spaces between N months and now")
	write       = flag.Bool("write", false,
		"if set will overwrite the bash history file with the timestamped version,"+
			"        default behaviour is to print to stdout")
)

func main() {
	flag.Parse()

	if *write {
		backup, err := timestamp.Update(*historyFile, *duration)
		if err != nil {
			log.Fatalln(err)
		}
		if backup == "" {
			fmt.Println("The history file has timestamps already.")
		} else {
			fmt.Println("History file converted, the original is at", backup)
		}
		return
	}

	historyIn, err := os.ReadFile(*historyFile)
	if err != nil {
		log.Fatalln(err)
	}
	fmt.Println(string(timestamp.Convert(historyIn, *duration)))
}
