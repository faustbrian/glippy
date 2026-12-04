package shared

import "sync"

type Lock = sync.Mutex

type Guarded struct{ mu sync.Mutex }

func NewMutex() *sync.Mutex { return new(sync.Mutex) }

func Pair() (map[string][]*sync.RWMutex, struct{ mu sync.Mutex }) { return nil, struct{ mu sync.Mutex }{} }

type Box[T any] struct{ value T }

func NewBox[T any]() Box[T] { return Box[T]{} }
func Join(sync.RWMutex) map[sync.RWMutex]*sync.Mutex { return nil }

func Channels() (chan sync.Mutex, [2]sync.Mutex, error) { return nil, [2]sync.Mutex{}, nil }
func Keyed() map[sync.Mutex]int { return nil }
func Boxed() Box[*sync.Mutex] { return Box[*sync.Mutex]{} }

type LockPtr = *sync.Mutex

type MutexBox = Box[sync.Mutex]
