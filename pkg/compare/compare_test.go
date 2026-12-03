package compare

import (
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsIncreasing(t *testing.T) {
	// 定义测试用例结构体
	type testCase struct {
		name     string
		input    any
		expected bool
	}

	// 创建测试用例
	testCases := []testCase{
		{
			name:     "Increasing Numbers",
			input:    []float64{1.0, 2.0, 3.5, 4.1},
			expected: true,
		},
		{
			name:     "Increasing Strings",
			input:    []string{"apple", "banana", "cherry", "date"},
			expected: true,
		},
		{
			name:     "Numeric Strings",
			input:    []string{"1", "2", "3", "4"},
			expected: true,
		},
		{
			name:     "Single Element",
			input:    []string{"1"},
			expected: true,
		},
		{
			name:     "Non-Increasing Numbers",
			input:    []float64{1.0, 3.0, 2.5, 4.1},
			expected: false,
		},
		{
			name:     "Non-Increasing Strings",
			input:    []string{"apple", "banana", "banana", "date"},
			expected: false,
		},
	}

	// 迭代测试用例
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			switch v := tc.input.(type) {
			case []float64:
				assert.Equal(t, tc.expected, IsIncreasing(v, 0))
			case []string:
				assert.Equal(t, tc.expected, IsIncreasing(v, 0))
			default:
				t.Fatalf("unsupported type %T", tc.input)
			}
		})
	}
}

func TestIsIncreasingStartingIndex(t *testing.T) {
	assert.True(t, IsIncreasing([]int{1, 2, 3}, -1))
	assert.False(t, IsIncreasing([]int{2, 1, 3}, -1))
	assert.True(t, IsIncreasing([]int{2, 1, 3}, 1))
	assert.True(t, IsIncreasing([]int{1, 1}, 2))
	assert.True(t, IsIncreasing([]int(nil), -1))
	large := make([]int, 1_000_000)
	for index := range large {
		large[index] = index
	}
	assert.True(t, IsIncreasing(large, 0))
}

func TestLessOrdersNumericAndOtherStrings(t *testing.T) {
	type label string
	values := []label{"2a", "10", "3", "NaN", "-Inf", "+Inf", "02", "2", "apple"}
	slices.SortStableFunc(values, func(a, b label) int {
		if Less(a, b) {
			return -1
		}
		if Less(b, a) {
			return 1
		}
		return 0
	})
	assert.Equal(t, []label{"NaN", "-Inf", "02", "2", "3", "10", "+Inf", "2a", "apple"}, values)
	for _, a := range values {
		assert.False(t, Less(a, a))
		for _, b := range values {
			for _, c := range values {
				if Less(a, b) && Less(b, c) && !Less(a, c) {
					t.Fatalf("Less is not transitive for %q, %q, %q", a, b, c)
				}
			}
		}
	}
	assert.False(t, Less("2", "02"))
	assert.False(t, Less("02", "2"))
	assert.True(t, Less(math.NaN(), 1.0))
	assert.False(t, Less(1.0, math.NaN()))
}
