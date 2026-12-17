//go:build ignore

package main

import (
	"bytes"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BRUHItsABunny/gomedia/go-mpeg2"
)

// example_merge_ts merges all .ts files in a directory into a single output .ts file
// Usage: example_merge_ts <input_directory> <output_file.ts>
//
// Files are sorted alphabetically by name before merging.
// This handles proper timestamp normalization to ensure the output file plays correctly.

func main() {
	if len(os.Args) < 3 {
		fmt.Println("Usage: example_merge_ts <input_directory> <output_file.ts>")
		fmt.Println("Example: example_merge_ts ./segments output.ts")
		os.Exit(1)
	}

	inputDir := os.Args[1]
	outputFile := os.Args[2]

	// Find all .ts files in the directory
	tsFiles, err := findTSFiles(inputDir)
	if err != nil {
		fmt.Printf("Error finding TS files: %v\n", err)
		os.Exit(1)
	}

	if len(tsFiles) == 0 {
		fmt.Println("No .ts files found in directory:", inputDir)
		os.Exit(1)
	}

	fmt.Printf("Found %d TS files to merge:\n", len(tsFiles))
	for i, f := range tsFiles {
		fmt.Printf("  %d: %s\n", i+1, filepath.Base(f))
	}

	// Create output file
	outFd, err := os.OpenFile(outputFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0666)
	if err != nil {
		fmt.Printf("Error creating output file: %v\n", err)
		os.Exit(1)
	}
	defer outFd.Close()

	// Track streams across all files
	streamPids := make(map[mpeg2.TS_STREAM_TYPE]uint16)

	// Track cumulative time offset (in ms)
	var cumulativeOffset uint64 = 0

	// Create muxer
	muxer := mpeg2.NewTSMuxer()
	muxer.OnPacket = func(pkg []byte) {
		outFd.Write(pkg)
	}

	// Process each file
	for fileIdx, tsFile := range tsFiles {
		fmt.Printf("Processing file %d/%d: %s\n", fileIdx+1, len(tsFiles), filepath.Base(tsFile))

		// Read the TS file
		inFd, err := os.Open(tsFile)
		if err != nil {
			fmt.Printf("Error opening %s: %v\n", tsFile, err)
			continue
		}

		buf, err := ioutil.ReadAll(inFd)
		inFd.Close()
		if err != nil {
			fmt.Printf("Error reading %s: %v\n", tsFile, err)
			continue
		}

		// Collect frames from this segment with their timestamps
		type frameData struct {
			cid   mpeg2.TS_STREAM_TYPE
			frame []byte
			pts   uint64
			dts   uint64
		}
		var frames []frameData

		// Demux the file
		demuxer := mpeg2.NewTSDemuxer()
		demuxer.OnFrame = func(cid mpeg2.TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
			// Store frame for later processing
			frameCopy := make([]byte, len(frame))
			copy(frameCopy, frame)
			frames = append(frames, frameData{cid: cid, frame: frameCopy, pts: pts, dts: dts})
		}

		err = demuxer.Input(bytes.NewReader(buf))
		if err != nil {
			fmt.Printf("Error demuxing %s: %v\n", tsFile, err)
			continue
		}

		if len(frames) == 0 {
			fmt.Printf("  No frames found in segment\n")
			continue
		}

		// Find the minimum timestamp in this segment (the base time)
		var segmentBasePts uint64 = ^uint64(0)
		var segmentMaxPts uint64 = 0
		for _, f := range frames {
			if f.pts < segmentBasePts {
				segmentBasePts = f.pts
			}
			if f.pts > segmentMaxPts {
				segmentMaxPts = f.pts
			}
		}

		// Set up streams on first file
		if fileIdx == 0 {
			for _, f := range frames {
				if _, exists := streamPids[f.cid]; !exists {
					pid := muxer.AddStream(f.cid)
					streamPids[f.cid] = pid
					fmt.Printf("  Added stream: %s (PID: 0x%x)\n", streamTypeName(f.cid), pid)
				}
			}
		}

		// Write frames with normalized timestamps
		// Normalized = (original - segment_base) + cumulative_offset
		for _, f := range frames {
			pid, exists := streamPids[f.cid]
			if !exists {
				// Stream type not seen in first file, add it now
				pid = muxer.AddStream(f.cid)
				streamPids[f.cid] = pid
				fmt.Printf("  Added new stream: %s (PID: 0x%x)\n", streamTypeName(f.cid), pid)
			}

			// Normalize timestamps: subtract segment base, add cumulative offset
			normalizedPts := (f.pts - segmentBasePts) + cumulativeOffset
			normalizedDts := (f.dts - segmentBasePts) + cumulativeOffset

			// Handle case where DTS might be slightly before PTS base
			if f.dts < segmentBasePts {
				normalizedDts = cumulativeOffset
			}

			err := muxer.Write(pid, f.frame, normalizedPts, normalizedDts)
			if err != nil {
				fmt.Printf("Error writing frame: %v\n", err)
			}
		}

		// Calculate segment duration and update cumulative offset
		segmentDuration := segmentMaxPts - segmentBasePts
		// Add a small gap (one frame at 30fps = ~33ms) to avoid timestamp collision
		cumulativeOffset += segmentDuration + 34

		fmt.Printf("  Segment: base=%d ms, duration=%d ms, next_offset=%d ms\n",
			segmentBasePts, segmentDuration, cumulativeOffset)
	}

	fmt.Printf("\nMerge complete! Output: %s\n", outputFile)
	fmt.Printf("Total duration: ~%d ms (%.2f seconds)\n", cumulativeOffset, float64(cumulativeOffset)/1000.0)
}

func findTSFiles(dir string) ([]string, error) {
	var files []string

	entries, err := ioutil.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(strings.ToLower(name), ".ts") {
			files = append(files, filepath.Join(dir, name))
		}
	}

	// Sort files alphabetically
	sort.Strings(files)

	return files, nil
}

func streamTypeName(cid mpeg2.TS_STREAM_TYPE) string {
	switch cid {
	case mpeg2.TS_STREAM_H264:
		return "H.264"
	case mpeg2.TS_STREAM_H265:
		return "H.265/HEVC"
	case mpeg2.TS_STREAM_AAC:
		return "AAC"
	case mpeg2.TS_STREAM_AUDIO_MPEG1:
		return "MPEG-1 Audio"
	case mpeg2.TS_STREAM_AUDIO_MPEG2:
		return "MPEG-2 Audio"
	case mpeg2.TS_STREAM_ID3:
		return "Timed ID3 Metadata"
	default:
		return fmt.Sprintf("Unknown (0x%02x)", uint8(cid))
	}
}
