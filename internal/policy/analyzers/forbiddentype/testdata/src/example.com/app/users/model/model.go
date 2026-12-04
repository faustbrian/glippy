package model

import (
	"sync"
	. "sync/atomic"

	"example.com/app/shared"
)

type User struct {
	mu   sync.Mutex // want `architecture/forbidden-type-in-package: sync.Mutex is forbidden in package example.com/app/users/model: models are plain values`
	lock *shared.Lock // want `architecture/forbidden-type-in-package: sync.Mutex is forbidden in package example.com/app/users/model: models are plain values`
	read []sync.RWMutex // want `sync.RWMutex is forbidden`
	hits Int64 // want `sync/atomic.Int64 is forbidden in package example.com/app/users/model: counters belong to the service`
	safe shared.Guarded
	ptr  shared.LockPtr  // want `sync.Mutex is forbidden`
	box  shared.MutexBox // want `sync.Mutex is forbidden`
	once sync.Once
}

type Lock = sync.Mutex // want `sync.Mutex is forbidden`

func New() {
	inferred := shared.NewMutex() // want `architecture/forbidden-type-in-package: inferred has inferred type \*sync.Mutex, which uses sync.Mutex, forbidden in package example.com/app/users/model: models are plain values`
	var table, anonymous = shared.Pair() // want `table has inferred type map\[string\]\[\]\*sync.RWMutex` `anonymous has inferred type struct\{mu sync.Mutex\}`
	box := shared.NewBox[sync.Mutex]() // want `sync.Mutex is forbidden`
	boxed := shared.NewBox[shared.Lock]() // want `sync.Mutex is forbidden`
	var unboxed = shared.NewBox[*shared.Guarded]()
	mixed := map[sync.RWMutex]*shared.Guarded{} // want `sync.RWMutex is forbidden`
	crossed := shared.NewBox[map[sync.RWMutex]*sync.Mutex]() // want `sync.RWMutex is forbidden` `sync.Mutex is forbidden`
	partial := shared.Join(sync.RWMutex{}) // want `partial has inferred type map\[sync.RWMutex\]\*sync.Mutex, which uses sync.Mutex,` `sync.RWMutex is forbidden`
	via := shared.NewBox[shared.Box[*sync.Mutex]]() // want `sync.Mutex is forbidden`
	nested := shared.NewBox[shared.Box[*int]]()
	for _, item := range []*sync.Mutex{} { // want `sync.Mutex is forbidden`
		_ = item
	}
	for key := range map[[1]chan sync.Mutex]int{} { // want `sync.Mutex is forbidden`
		_ = key
	}
	guarded := shared.Guarded{}
	explicit := new(int)
	var typed *int = explicit
	_, _, _, _, _, _, _, _, _, _, _, _, _ = partial, inferred, table, anonymous, box, boxed, unboxed, mixed, crossed, via, nested, guarded, typed
}

func Generic[T any](value T) (T, error) {
	var copied T = value
	channel, array, err := shared.Channels() // want `channel has inferred type chan sync.Mutex` `array has inferred type \[2\]sync.Mutex`
	_, _ = channel, array
	for index := range 3 {
		_ = index
	}
	keyed := shared.Keyed() // want `keyed has inferred type map\[sync.Mutex\]int`
	_ = keyed
	constructor := shared.NewMutex // want `constructor has inferred type func\(\) \*sync.Mutex, which uses sync.Mutex`
	_ = constructor
	boxed, err := shared.Boxed(), err // want `boxed has inferred type example.com/app/shared.Box\[\*sync.Mutex\]`
	_ = boxed
	other, _, _ := shared.Channels() // want `other has inferred type chan sync.Mutex`
	_ = other
	return copied, err
}
