package service

import "sync"

type Service struct{ mu sync.Mutex }
