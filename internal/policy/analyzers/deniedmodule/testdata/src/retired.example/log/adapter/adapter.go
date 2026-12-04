package adapter

import (
	"legacy.example/errors"
	"retired.example/log"
)

func Print() error {
	log.Print()
	return errors.New("adapter")
}
