package rulecatalog_test

import (
	"testing"

	"github.com/faustbrian/glippy/internal/contracts"
)

func TestResourceNotClosedTreatsAddressAsHandOff(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"fmt"
	"os"
)

func closeFile(file **os.File) {}

func handedOff() {
	handedFile, _ := os.Create("a")
	defer closeFile(&handedFile)
}

func printed() {
	printedFile, _ := os.Create("b")
	fmt.Println(&printedFile)
}
`
	assertFormattingBorrowStarts(t, "resource-not-closed", input, "printedFile, _")
}

func TestResourceUsedAfterCloseForgetsValuesWhoseAddressIsTaken(t *testing.T) {
	t.Parallel()

	input := `package sample

import "os"

func reopen(file **os.File) {}

func reopened(buffer []byte) {
	file, _ := os.Open("a")
	_ = file.Close()
	reopen(&file)
	_, _ = file.Read(buffer)
}

func closedRead(buffer []byte) {
	file, _ := os.Open("b")
	_ = file.Close()
	_, _ = file.Read(buffer)
}
`
	result := runResourceUsedAfterClose(t, input, contracts.Set{})
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Range.Start < len(input) / 2 {
		t.Fatalf("result = %#v", result.Files)
	}
}
