package root

import (
	"fmt"

	"example.com/middle"
)

func Value() string { return fmt.Sprint(middle.Value()) }
