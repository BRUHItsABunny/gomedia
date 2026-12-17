//go:build ignore

package main

import (
	"fmt"
	"io"
	"os"

	mp4 "github.com/BRUHItsABunny/gomedia/go-mp4"
)

// Usage examples:
//
// Concatenate m4s segments into a single MP4:
//   go run example_m4s_concat_merge.go concat output.mp4 init.mp4 seg1.m4s seg2.m4s seg3.m4s
//
// Concatenate with fragmented output (crash-resilient):
//   go run example_m4s_concat_merge.go concat-fmp4 output.mp4 init.mp4 seg1.m4s seg2.m4s seg3.m4s
//
// Merge separate video and audio m4s streams:
//   go run example_m4s_concat_merge.go merge output.mp4 video_init.mp4 video1.m4s video2.m4s -- audio_init.mp4 audio1.m4s audio2.m4s
//
// Merge with fragmented output:
//   go run example_m4s_concat_merge.go merge-fmp4 output.mp4 video_init.mp4 video1.m4s video2.m4s -- audio_init.mp4 audio1.m4s audio2.m4s

func main() {
	if len(os.Args) < 4 {
		fmt.Println("usage: <concat|concat-fmp4|merge|merge-fmp4> output.mp4 <args...>")
		return
	}

	mode := os.Args[1]
	outputPath := os.Args[2]

	switch mode {
	case "concat", "concat-fmp4":
		concatExample(outputPath, os.Args[3:], mode == "concat-fmp4")
	case "merge", "merge-fmp4":
		mergeExample(outputPath, os.Args[3:], mode == "merge-fmp4")
	default:
		fmt.Println("unknown mode:", mode)
	}
}

func concatExample(outputPath string, args []string, fragment bool) {
	if len(args) < 2 {
		fmt.Println("usage: concat output.mp4 init.mp4 seg1.m4s [seg2.m4s ...]")
		return
	}

	initFile, err := os.Open(args[0])
	if err != nil {
		fmt.Println("open init segment:", err)
		return
	}
	defer initFile.Close()

	segments := make([]os.File, len(args)-1)
	segReaders := make([]io.ReadSeeker, len(args)-1)
	for i, path := range args[1:] {
		f, err := os.Open(path)
		if err != nil {
			fmt.Println("open segment:", err)
			return
		}
		segments[i] = *f
		segReaders[i] = f
		defer f.Close()
	}

	outFile, err := os.OpenFile(outputPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0666)
	if err != nil {
		fmt.Println("create output:", err)
		return
	}
	defer outFile.Close()

	var options []mp4.MuxOption
	if fragment {
		options = append(options, mp4.WithFragmentOutput())
	}

	if err := mp4.ConcatM4S(outFile, initFile, segReaders, options...); err != nil {
		fmt.Println("ConcatM4S error:", err)
		return
	}

	fmt.Println("wrote", outputPath)
}

func mergeExample(outputPath string, args []string, fragment bool) {
	// Split args by "--" into streams
	var streamArgs [][]string
	current := []string{}
	for _, arg := range args {
		if arg == "--" {
			if len(current) > 0 {
				streamArgs = append(streamArgs, current)
			}
			current = []string{}
		} else {
			current = append(current, arg)
		}
	}
	if len(current) > 0 {
		streamArgs = append(streamArgs, current)
	}

	if len(streamArgs) < 2 {
		fmt.Println("usage: merge output.mp4 init1.mp4 seg1.m4s ... -- init2.mp4 seg2.m4s ...")
		return
	}

	streams := make([]mp4.M4SStream, len(streamArgs))
	for i, sargs := range streamArgs {
		if len(sargs) < 2 {
			fmt.Printf("stream %d needs at least init + 1 segment\n", i)
			return
		}
		initFile, err := os.Open(sargs[0])
		if err != nil {
			fmt.Println("open init:", err)
			return
		}
		defer initFile.Close()
		streams[i].Init = initFile

		for _, path := range sargs[1:] {
			f, err := os.Open(path)
			if err != nil {
				fmt.Println("open segment:", err)
				return
			}
			defer f.Close()
			streams[i].Segments = append(streams[i].Segments, f)
		}
	}

	outFile, err := os.OpenFile(outputPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0666)
	if err != nil {
		fmt.Println("create output:", err)
		return
	}
	defer outFile.Close()

	var options []mp4.MuxOption
	if fragment {
		options = append(options, mp4.WithFragmentOutput())
	}

	if err := mp4.MergeM4S(outFile, streams, options...); err != nil {
		fmt.Println("MergeM4S error:", err)
		return
	}

	fmt.Println("wrote", outputPath)
}
