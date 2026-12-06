package rulecatalog_test

import (
	"testing"
)

const moduloIndexInput = `package sample

import (
	"hash/fnv"
	"unsafe"
)

func reported(items []string, hash int, offset int64) (string, string) {
	shifted := offset - 1
	return items[hash%len(items)], items[shifted%int64(len(items))]
}

func reportedSlice(items []string, start int) []string {
	return items[start%len(items):]
}

func nonNegative(items []string, small uint16, count int) string {
	total := 0
	for index := range items {
		total += index
	}
	counter := 0
	counter++
	if count < 0 {
		return ""
	}
	return items[int(small)%len(items)] +
		items[len(items)%3] +
		items[7%len(items)] +
		items[total%len(items)] +
		items[counter%len(items)] +
		items[count%len(items)]
}

func canonical(items []string, offset int) string {
	return items[(offset%len(items)+len(items))%len(items)]
}

func masked(items []string, offset int, small int32) string {
	return items[(offset&0xff)%len(items)] + items[int64(small&0x7f)%int64(len(items))]
}

func bounded(items []string, wide uint64) string {
	return items[int(wide>>33)%len(items)] +
		items[int(wide&0x7fffffff)%len(items)] +
		items[int(uint64(uint16(wide)))%len(items)] +
		items[int(wide%1000)%len(items)] +
		items[int(wide/(1<<33))%len(items)] +
		items[int(wide%uint64(len(items)))%len(items)]
}

func unsigned(items []string, hash uint) string {
	return items[hash%uint(len(items))]
}

func mapped(values map[int]string, key int) string {
	return values[key%4]
}

func rangeValues(items []string, weights []int, names map[int]string) string {
	result := ""
	for _, weight := range weights {
		result += items[weight%len(items)]
	}
	for key := range names {
		result += items[key%len(items)]
	}
	return result
}

func incrementedParameter(items []string, position int) string {
	position++
	return items[position%len(items)]
}

func swapped(items []string, lo, hi int) string {
	lo, hi = hi, lo
	same := lo
	same = same
	return items[lo%len(items)] + items[same%len(items)]
}

func platform(items []string, half uint32, name string) string {
	hasher := fnv.New32a()
	hasher.Write([]byte(name))
	return items[int(half)%len(items)] + items[int(hasher.Sum32())%len(items)]
}

func wideMask(items []string, wide uint64) string {
	return items[int(wide&0xffffffff)%len(items)] +
		items[int(wide>>1)%len(items)]
}

func wrapped(items []string, wide uint64, word uint, name string, pointer unsafe.Pointer) (string, string) {
	hasher := fnv.New64a()
	hasher.Write([]byte(name))
	bucket := int(hasher.Sum64())
	return items[int(wide)%len(items)], items[bucket%len(items)] +
		items[int64(word)%int64(len(items))] +
		items[int64(wide)%int64(len(items))] +
		items[int(uintptr(pointer))%len(items)]
}

func narrowedLocals(items []string, name string) string {
	hasher := fnv.New64a()
	hasher.Write([]byte(name))
	slot := hasher.Sum64() % 1024
	hi := hasher.Sum64() >> 33
	return items[int(slot)%len(items)] + items[int(hi)%len(items)]
}

func wrappedChecked(items []string, wide uint64) string {
	value := int(wide)
	if value < 0 {
		value = -value
	}
	return items[value%len(items)]
}

func wrappedSwap(items []string, wide uint64) string {
	left := int(wide)
	right := left
	left, right = right, left
	return items[left%len(items)]
}
`

func TestNegativeModuloIndexReportsSignedDividends(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "negative-modulo-index", moduloIndexInput)
	assertRuleRanges(
		t,
		moduloIndexInput,
		result,
		"negative-modulo-index",
		"negative-modulo-index",
		[]string{
			"hash%len(items)",
			"shifted%int64(len(items))",
			"start%len(items)",
			"weight%len(items)",
			"key%len(items)",
			"position%len(items)",
			"lo%len(items)",
			"same%len(items)",
			"int(half)%len(items)",
			"int(hasher.Sum32())%len(items)",
			"int(wide&0xffffffff)%len(items)",
			"int(wide>>1)%len(items)",
			"int64(word)%int64(len(items))",
			"int(uintptr(pointer))%len(items)",
			"left%len(items)",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"hash % len(items) is negative when hash is negative, which makes the index panic" {
		t.Fatalf(
			"negative-modulo-index message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}

func TestWrappedUnsignedModuloIndexReportsWrappingConversions(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "wrapped-unsigned-modulo-index", moduloIndexInput)
	assertRuleRanges(
		t,
		moduloIndexInput,
		result,
		"wrapped-unsigned-modulo-index",
		"wrapped-unsigned-modulo-index",
		[]string{
			"int(wide)%len(items)",
			"bucket%len(items)",
			"int64(wide)%int64(len(items))",
		},
	)
	if result.Files[0].Diagnostics[0].Message !=
		"int(wide) % len(items) is negative whenever the unsigned value converted into int(wide) has its top bit set, which makes the index panic" {
		t.Fatalf(
			"wrapped-unsigned-modulo-index message = %q",
			result.Files[0].Diagnostics[0].Message,
		)
	}
}
