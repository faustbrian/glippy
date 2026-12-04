package deep

import (
	"vendor.example/client"
	"vendor.example/logging"
)

func Call() error {
	logging.Print()
	return client.Call()
}
