package codec

import "errors"

// VP9 frame marker constant (2 bits, must be 0x2)
const VP9FrameMarker = 0x02

// VP9 sync code bytes for keyframes
const (
	VP9SyncByte1 = 0x49
	VP9SyncByte2 = 0x83
	VP9SyncByte3 = 0x42
)

// VP9 color space constants
const (
	VP9ColorSpaceUnknown  = 0
	VP9ColorSpaceBT601    = 1
	VP9ColorSpaceBT709    = 2
	VP9ColorSpaceSMPTE170 = 3
	VP9ColorSpaceSMPTE240 = 4
	VP9ColorSpaceBT2020   = 5
	VP9ColorSpaceReserved = 6
	VP9ColorSpaceRGB      = 7 // sRGB
)

// VP9FrameTag contains the frame header information parsed from VP9 uncompressed header
type VP9FrameTag struct {
	FrameType          uint32 // 0: Key frame, 1: Inter frame
	Profile            uint32 // 0-3
	ShowExistingFrame  uint32 // If 1, show a previously decoded frame
	ShowFrame          uint32 // If 1, show this frame
	ErrorResilientMode uint32 // Error resilient mode flag
	IntraOnly          uint32 // Intra-only frame (for non-keyframes)
}

// VP9KeyFrameHead contains the keyframe header information
type VP9KeyFrameHead struct {
	Width        int
	Height       int
	RenderWidth  int
	RenderHeight int
	ColorSpace   int
	ColorRange   int // 0: studio swing, 1: full swing
	BitDepth     int // 8, 10, or 12
	SubsamplingX int
	SubsamplingY int
}

// DecodeVP9FrameTag parses the VP9 uncompressed header to extract frame metadata
// VP9 uncompressed header format:
// - frame_marker: 2 bits (must be 0x2)
// - profile_low_bit: 1 bit
// - profile_high_bit: 1 bit
// - (if profile == 3) reserved_zero: 1 bit
// - show_existing_frame: 1 bit
// - frame_type: 1 bit (0 = keyframe, 1 = inter frame)
// - show_frame: 1 bit
// - error_resilient_mode: 1 bit
func DecodeVP9FrameTag(frame []byte) (*VP9FrameTag, error) {
	if len(frame) < 2 {
		return nil, errors.New("frame bytes < 2")
	}

	bs := NewBitStream(frame)
	tag := &VP9FrameTag{}

	// frame_marker: 2 bits, must be 0x2
	frameMarker := bs.GetBits(2)
	if frameMarker != VP9FrameMarker {
		return nil, errors.New("invalid VP9 frame marker")
	}

	// profile: profile_low_bit + profile_high_bit
	profileLow := bs.GetBits(1)
	profileHigh := bs.GetBits(1)
	tag.Profile = uint32((profileHigh << 1) | profileLow)

	// if profile == 3, read reserved_zero bit
	if tag.Profile == 3 {
		if bs.RemainBits() < 1 {
			return nil, errors.New("not enough bits for profile 3 reserved bit")
		}
		bs.GetBits(1) // reserved_zero, should be 0
	}

	// show_existing_frame: 1 bit
	tag.ShowExistingFrame = uint32(bs.GetBits(1))
	if tag.ShowExistingFrame == 1 {
		// If show_existing_frame is set, the rest of the header is different
		// frame_to_show_idx: 3 bits - we don't parse this for basic frame detection
		return tag, nil
	}

	// frame_type: 1 bit (0 = KEY_FRAME, 1 = NON_KEY_FRAME)
	tag.FrameType = uint32(bs.GetBits(1))

	// show_frame: 1 bit
	tag.ShowFrame = uint32(bs.GetBits(1))

	// error_resilient_mode: 1 bit
	tag.ErrorResilientMode = uint32(bs.GetBits(1))

	return tag, nil
}

// DecodeVP9KeyFrameHead parses the VP9 keyframe header to extract resolution and color info
// This must be called on a keyframe after the frame tag
func DecodeVP9KeyFrameHead(frame []byte) (*VP9KeyFrameHead, error) {
	if len(frame) < 10 {
		return nil, errors.New("frame bytes < 10")
	}

	bs := NewBitStream(frame)

	// Skip frame tag first
	// frame_marker: 2 bits
	frameMarker := bs.GetBits(2)
	if frameMarker != VP9FrameMarker {
		return nil, errors.New("invalid VP9 frame marker")
	}

	// profile
	profileLow := bs.GetBits(1)
	profileHigh := bs.GetBits(1)
	profile := (profileHigh << 1) | profileLow

	// if profile == 3, skip reserved_zero bit
	if profile == 3 {
		bs.GetBits(1)
	}

	// show_existing_frame
	showExistingFrame := bs.GetBits(1)
	if showExistingFrame == 1 {
		return nil, errors.New("show_existing_frame is set, not a regular frame")
	}

	// frame_type
	frameType := bs.GetBits(1)
	if frameType != 0 {
		return nil, errors.New("not a keyframe")
	}

	// show_frame
	bs.GetBits(1)

	// error_resilient_mode
	bs.GetBits(1)

	// For keyframes, sync code follows
	// sync_byte_1, sync_byte_2, sync_byte_3
	syncByte1 := bs.GetBits(8)
	syncByte2 := bs.GetBits(8)
	syncByte3 := bs.GetBits(8)

	if syncByte1 != VP9SyncByte1 || syncByte2 != VP9SyncByte2 || syncByte3 != VP9SyncByte3 {
		return nil, errors.New("invalid VP9 sync code")
	}

	head := &VP9KeyFrameHead{}

	// Color config
	if profile >= 2 {
		// ten_or_twelve_bit: 1 bit
		tenOrTwelveBit := bs.GetBits(1)
		if tenOrTwelveBit == 1 {
			head.BitDepth = 12
		} else {
			head.BitDepth = 10
		}
	} else {
		head.BitDepth = 8
	}

	// color_space: 3 bits
	head.ColorSpace = int(bs.GetBits(3))

	if head.ColorSpace != VP9ColorSpaceRGB {
		// color_range: 1 bit
		head.ColorRange = int(bs.GetBits(1))

		if profile == 1 || profile == 3 {
			// subsampling_x: 1 bit
			head.SubsamplingX = int(bs.GetBits(1))
			// subsampling_y: 1 bit
			head.SubsamplingY = int(bs.GetBits(1))
			// reserved_zero: 1 bit
			bs.GetBits(1)
		} else {
			// Profile 0 and 2: always 4:2:0
			head.SubsamplingX = 1
			head.SubsamplingY = 1
		}
	} else {
		// RGB: no subsampling (4:4:4)
		head.ColorRange = 1 // Full range
		if profile == 1 || profile == 3 {
			head.SubsamplingX = 0
			head.SubsamplingY = 0
			// reserved_zero: 1 bit
			bs.GetBits(1)
		} else {
			return nil, errors.New("RGB not supported for profile 0 or 2")
		}
	}

	// Frame size
	// frame_width_minus_1: 16 bits
	head.Width = int(bs.GetBits(16)) + 1
	// frame_height_minus_1: 16 bits
	head.Height = int(bs.GetBits(16)) + 1

	// render_and_frame_size_different: 1 bit
	renderAndFrameSizeDifferent := bs.GetBits(1)
	if renderAndFrameSizeDifferent == 1 {
		// render_width_minus_1: 16 bits
		head.RenderWidth = int(bs.GetBits(16)) + 1
		// render_height_minus_1: 16 bits
		head.RenderHeight = int(bs.GetBits(16)) + 1
	} else {
		head.RenderWidth = head.Width
		head.RenderHeight = head.Height
	}

	return head, nil
}

// IsVP9KeyFrame checks if the given frame is a VP9 keyframe
func IsVP9KeyFrame(frame []byte) bool {
	tag, err := DecodeVP9FrameTag(frame)
	if err != nil {
		return false
	}

	// ShowExistingFrame must be 0 and FrameType must be 0 (keyframe)
	return tag.ShowExistingFrame == 0 && tag.FrameType == 0
}

// GetVP9Resolution extracts the video resolution from a VP9 keyframe
// Returns width, height, and any error encountered
func GetVP9Resolution(frame []byte) (width int, height int, err error) {
	if !IsVP9KeyFrame(frame) {
		return 0, 0, errors.New("the frame is not a keyframe")
	}

	head, err := DecodeVP9KeyFrameHead(frame)
	if err != nil {
		return 0, 0, err
	}
	return head.Width, head.Height, nil
}

// GetVP9Resloution is an alias for GetVP9Resolution for backward compatibility
// Deprecated: Use GetVP9Resolution instead
func GetVP9Resloution(frame []byte) (width int, height int, err error) {
	return GetVP9Resolution(frame)
}

// ParseVP9SuperframeIndex parses the VP9 superframe index if present
// A superframe contains multiple frames in a single packet
// Returns the frame sizes and count, or nil if not a superframe
func ParseVP9SuperframeIndex(data []byte) ([]int, error) {
	if len(data) < 2 {
		return nil, nil
	}

	// Superframe marker is at the end of the data
	// Format: 110 | frames_in_superframe_minus_1 (3 bits) | bytes_per_framesize_minus_1 (2 bits)
	marker := data[len(data)-1]
	if (marker & 0xE0) != 0xC0 {
		// Not a superframe
		return nil, nil
	}

	framesInSuperframe := int((marker>>3)&0x07) + 1
	bytesPerFramesize := int(marker&0x03) + 1

	indexSize := 2 + framesInSuperframe*bytesPerFramesize
	if len(data) < indexSize {
		return nil, errors.New("superframe index extends beyond data")
	}

	// Verify the marker at the beginning of the index
	indexStart := len(data) - indexSize
	if data[indexStart] != marker {
		return nil, errors.New("superframe index marker mismatch")
	}

	frameSizes := make([]int, framesInSuperframe)
	for i := 0; i < framesInSuperframe; i++ {
		offset := indexStart + 1 + i*bytesPerFramesize
		var size int
		for j := 0; j < bytesPerFramesize; j++ {
			size |= int(data[offset+j]) << (j * 8)
		}
		frameSizes[i] = size
	}

	return frameSizes, nil
}

// GetVP9Profile returns the VP9 profile from a frame
func GetVP9Profile(frame []byte) (int, error) {
	tag, err := DecodeVP9FrameTag(frame)
	if err != nil {
		return 0, err
	}
	return int(tag.Profile), nil
}
