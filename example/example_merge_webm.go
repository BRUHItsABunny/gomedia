//go:build ignore

package main

import (
	"fmt"
	"io"
	"os"
	"sort"

	webm "github.com/BRUHItsABunny/gomedia/go-webm"
)

// This example demonstrates how to merge two WebM files:
// - One containing a video stream (VP9)
// - One containing an audio stream (Opus)
// Into a single WebM file containing both streams.

func main() {
	if len(os.Args) < 4 {
		fmt.Println("Usage: example_merge_webm <video.webm> <audio.webm> <output.webm>")
		fmt.Println("")
		fmt.Println("This tool merges a video-only WebM file with an audio-only WebM file")
		fmt.Println("into a single WebM file containing both streams.")
		fmt.Println("")
		fmt.Println("The video track will be stream 0, audio will be stream 1.")
		os.Exit(1)
	}

	videoFile := os.Args[1]
	audioFile := os.Args[2]
	outputFile := os.Args[3]

	if err := mergeWebM(videoFile, audioFile, outputFile); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Successfully merged %s and %s into %s\n", videoFile, audioFile, outputFile)
}

func mergeWebM(videoPath, audioPath, outputPath string) error {
	// Open video file
	videoReader, err := os.Open(videoPath)
	if err != nil {
		return fmt.Errorf("failed to open video file: %w", err)
	}
	defer videoReader.Close()

	// Open audio file
	audioReader, err := os.Open(audioPath)
	if err != nil {
		return fmt.Errorf("failed to open audio file: %w", err)
	}
	defer audioReader.Close()

	// Create output file
	outputWriter, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("failed to create output file: %w", err)
	}
	defer outputWriter.Close()

	// Create demuxers
	videoDemuxer := webm.CreateWebMDemuxer(videoReader)
	audioDemuxer := webm.CreateWebMDemuxer(audioReader)

	// Read headers
	videoTracks, err := videoDemuxer.ReadHeader()
	if err != nil {
		return fmt.Errorf("failed to read video header: %w", err)
	}

	audioTracks, err := audioDemuxer.ReadHeader()
	if err != nil {
		return fmt.Errorf("failed to read audio header: %w", err)
	}

	// Find video and audio tracks
	var videoTrack *webm.TrackInfo
	var audioTrack *webm.TrackInfo

	for i := range videoTracks {
		if videoTracks[i].TrackType == webm.TrackTypeVideo {
			videoTrack = &videoTracks[i]
			break
		}
	}

	for i := range audioTracks {
		if audioTracks[i].TrackType == webm.TrackTypeAudio {
			audioTrack = &audioTracks[i]
			break
		}
	}

	if videoTrack == nil {
		return fmt.Errorf("no video track found in %s", videoPath)
	}
	if audioTrack == nil {
		return fmt.Errorf("no audio track found in %s", audioPath)
	}

	fmt.Printf("Video: %s %dx%d\n", videoTrack.CodecID, videoTrack.PixelWidth, videoTrack.PixelHeight)
	fmt.Printf("Audio: %s %.0fHz %d channels\n", audioTrack.CodecID, audioTrack.SamplingFrequency, audioTrack.Channels)

	// Create muxer
	muxer := webm.CreateWebMMuxer(outputWriter)

	// Add video track first (stream 0) - use AddVideoTrackFromInfo to preserve color metadata
	outVideoTrack := muxer.AddVideoTrackFromInfo(videoTrack)

	// Add audio track (stream 1) - use AddAudioTrackFromInfo to preserve all metadata
	outAudioTrack := muxer.AddAudioTrackFromInfo(audioTrack)

	fmt.Printf("Output video track: %d\n", outVideoTrack)
	fmt.Printf("Output audio track: %d\n", outAudioTrack)

	// Write header
	if err := muxer.WriteHeader(); err != nil {
		return fmt.Errorf("failed to write header: %w", err)
	}

	// Collect all packets from both files
	type packetEntry struct {
		trackNumber uint64
		data        []byte
		timestamp   int64
		keyframe    bool
	}

	var packets []packetEntry

	// Read all video packets
	fmt.Println("Reading video packets...")
	videoCount := 0
	for {
		pkt, err := videoDemuxer.ReadPacket()
		if err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("failed to read video packet: %w", err)
		}
		if pkt.TrackNumber == videoTrack.TrackNumber {
			packets = append(packets, packetEntry{
				trackNumber: outVideoTrack,
				data:        pkt.Data,
				timestamp:   pkt.Timestamp,
				keyframe:    pkt.IsKeyframe,
			})
			videoCount++
		}
	}
	fmt.Printf("Read %d video packets\n", videoCount)

	// Read all audio packets
	fmt.Println("Reading audio packets...")
	audioCount := 0
	for {
		pkt, err := audioDemuxer.ReadPacket()
		if err != nil {
			if err == io.EOF {
				break
			}
			return fmt.Errorf("failed to read audio packet: %w", err)
		}
		if pkt.TrackNumber == audioTrack.TrackNumber {
			packets = append(packets, packetEntry{
				trackNumber: outAudioTrack,
				data:        pkt.Data,
				timestamp:   pkt.Timestamp,
				keyframe:    pkt.IsKeyframe,
			})
			audioCount++
		}
	}
	fmt.Printf("Read %d audio packets\n", audioCount)

	// Sort packets by timestamp
	sort.Slice(packets, func(i, j int) bool {
		return packets[i].timestamp < packets[j].timestamp
	})

	// Write all packets
	fmt.Printf("Writing %d packets...\n", len(packets))
	for _, pkt := range packets {
		if err := muxer.WritePacket(pkt.trackNumber, pkt.data, pkt.timestamp, pkt.keyframe); err != nil {
			return fmt.Errorf("failed to write packet: %w", err)
		}
	}

	// Write trailer
	if err := muxer.WriteTrailer(); err != nil {
		return fmt.Errorf("failed to write trailer: %w", err)
	}

	return nil
}
