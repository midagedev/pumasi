package main

import "errors"

var errRunHere = errors.New("run and lend do not work on Windows yet")

func runRun([]string) error  { return errRunHere }
func runLend([]string) error { return errRunHere }
