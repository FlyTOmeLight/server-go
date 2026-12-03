package compare

import (
	"cmp"
	"reflect"
	"strconv"
)

// Ordered 是一个自定义约束，表示可以进行顺序比较的类型
type Ordered interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 | ~string
}

// IsIncreasing reports whether arr is strictly increasing from index onward.
// Negative indices start at the beginning of arr.
func IsIncreasing[T Ordered](arr []T, index int) bool {
	for i := max(index, 0); i < len(arr)-1; i++ {
		if !Less(arr[i], arr[i+1]) {
			return false
		}
	}
	return true
}

// Less orders numeric strings by their parsed float64 values before other
// strings, which are ordered lexicographically. NaN sorts before other numbers.
func Less[T Ordered](a, b T) bool {
	aValue := reflect.ValueOf(a)
	if aValue.Kind() != reflect.String {
		return cmp.Less(a, b)
	}
	aString, bString := aValue.String(), reflect.ValueOf(b).String()
	aNumber, aErr := strconv.ParseFloat(aString, 64)
	bNumber, bErr := strconv.ParseFloat(bString, 64)
	if aErr == nil && bErr == nil {
		return cmp.Less(aNumber, bNumber)
	}
	if (aErr == nil) != (bErr == nil) {
		return aErr == nil
	}
	return aString < bString
}
