package main

import "context"

func Example() {
	if err := run(context.Background(), ""); err != nil {
		panic(err)
	}
	// Output:
	// Eastbound: 08:12 to Saltmarsh
	// Westbound: 08:19 to Alder Park
}
