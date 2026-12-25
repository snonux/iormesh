package stacks

import (
	"encoding/hex"
	"testing"
)

// TestPythonLine: the line of every instruction of one function, by the
// tables real interpreters compiled it to and against what they say
// themselves (dis.findlinestarts on 3.9, code.co_lines from 3.10; 0 is
// None). The function has a call over two lines, a comprehension and a
// finally block, whose lines go back.
func TestPythonLine(t *testing.T) {
	for _, c := range []struct {
		minor int
		first int32
		table string
		want  []int32
	}{
		{9, 2, "000212010402040102ff0603020102ff04020201040208fe0202",
			[]int32{4, 4, 4, 4, 4, 4, 4, 4, 4, 5, 5, 7, 7, 8, 7, 7, 7, 10, 11, 10, 10,
				12, 13, 13, 15, 15, 15, 15, 13, 15, 15, 15, 15, 15, 15, 15}},
		{10, 2, "120204010402020106ff0203020104ff020204011402",
			[]int32{4, 4, 4, 4, 4, 4, 4, 4, 4, 5, 5, 7, 7, 8, 7, 7, 7, 10, 11, 10, 10,
				12, 13, 13, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15}},
		{11, 2, "8000e0081dd0081d9545982191489448d0081dd1081dd4081d8041d80708f000" +
			"06050fe5080c8851d80d0ef103010910f400010910f000010910f000010910f5" +
			"06000f19d80c0df103010f0ff400010f0ff00001090ff004030511d80f10e508" +
			"0d886189088c0888088808f88d05886189088c0888088808f8f8f8",
			[]int32{2, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
				4, 4, 4, 4, 5, 5, 7, 7, 7, 7, 7, 7, 7, 8, 7, 7, 7, 7, 7, 7, 7, 7,
				7, 10, 10, 10, 10, 10, 10, 11, 10, 10, 10, 10, 10, 10, 10, 10, 12,
				13, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15,
				15, 0, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15,
				15, 0, 0, 0}},
		{13, 2, "8000e4141998219448d3081d924888718a1191488041d0081dde0708e4080c88" +
			"51d80d0ef503010910f406000f19d80c0df303010f0ff00001090ff004030511" +
			"d80f10e4080d88618d08f9f21700091ef8f41600090e88618d08fa",
			[]int32{2, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
				4, 4, 4, 4, 4, 5, 5, 5, 5, 5, 5, 5, 7, 7, 7, 7, 7, 7, 8, 7, 7, 7,
				7, 7, 7, 10, 10, 10, 10, 10, 11, 10, 10, 10, 10, 10, 12, 13, 15,
				15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 0, 0, 4, 4, 4, 0, 15,
				15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 0, 0, 0}},
		{14, 2, "8000e4141998219448d3081d914888718a1191488041d0081ddf0708e4080c88" +
			"51d80d0ef503010910f406000f19d80c0df303010f0ff00001090ff004030511" +
			"d80f10e4080d88618d08f9f21700091ef8f41600090e88618d08fa",
			[]int32{2, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
				4, 4, 4, 4, 5, 5, 5, 5, 5, 5, 5, 5, 7, 7, 7, 7, 7, 7, 8, 7, 7, 7,
				7, 7, 7, 10, 10, 10, 10, 10, 11, 10, 10, 10, 10, 10, 12, 13, 15,
				15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 0, 0, 4, 4, 4, 0, 15,
				15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 0, 0, 0}},
	} {
		table, err := hex.DecodeString(c.table)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range c.want {
			if got := pythonLine(c.minor, table, c.first, int32(2*i)); got != want {
				t.Errorf("3.%d: line of offset %d = %d, want %d", c.minor, 2*i, got, want)
			}
		}
		if got := pythonLine(c.minor, table, c.first, -1); got != c.first {
			t.Errorf("3.%d: line before the first instruction = %d, want %d", c.minor, got, c.first)
		}
		// A table cut anywhere, as a lost part leaves it, gives some answer.
		for n := range table {
			pythonLine(c.minor, table[:n], c.first, int32(2*len(c.want)))
		}
	}
}
