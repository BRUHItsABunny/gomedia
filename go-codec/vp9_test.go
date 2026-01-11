package codec

import (
	"testing"
)

// Test VP9 frame data construction:
// VP9 keyframe header (Profile 0, 1920x1080, BT601 colorspace):
// Byte 0: frame_marker(10) profile_low(0) profile_high(0) show_existing(0) frame_type(0) show_frame(1) error_resilient(0) = 0x82
// Bytes 1-3: sync code = 0x49 0x83 0x42
// Byte 4: color_space(001) color_range(0) width[15:12](0000) = 0x20
// Byte 5: width[11:4] = 0x77 (1919 = 0x077F)
// Byte 6: width[3:0](1111) height[15:12](0000) = 0xF0
// Byte 7: height[11:4] = 0x43 (1079 = 0x0437)
// Byte 8: height[3:0](0111) render_different(0) padding(000) = 0x70

func TestDecodeVP9FrameTag(t *testing.T) {
	tests := []struct {
		name               string
		frame              []byte
		wantProfile        uint32
		wantFrameType      uint32
		wantShowFrame      uint32
		wantErrorResilient uint32
		wantErr            bool
	}{
		{
			name: "keyframe_profile0",
			// frame_marker=10, profile=0, show_existing=0, frame_type=0, show_frame=1, error_resilient=0
			frame:              []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantProfile:        0,
			wantFrameType:      0, // keyframe
			wantShowFrame:      1,
			wantErrorResilient: 0,
			wantErr:            false,
		},
		{
			name: "interframe_profile0",
			// frame_marker=10, profile=0, show_existing=0, frame_type=1, show_frame=1, error_resilient=0
			frame:              []byte{0x86, 0x00, 0x00},
			wantProfile:        0,
			wantFrameType:      1, // inter frame
			wantShowFrame:      1,
			wantErrorResilient: 0,
			wantErr:            false,
		},
		{
			name: "keyframe_profile1",
			// frame_marker=10, profile_low=1, profile_high=0, show_existing=0, frame_type=0, show_frame=1, error_resilient=0
			// 1010 0010 = 0xA2
			frame:              []byte{0xA2, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantProfile:        1,
			wantFrameType:      0,
			wantShowFrame:      1,
			wantErrorResilient: 0,
			wantErr:            false,
		},
		{
			name: "keyframe_profile2",
			// frame_marker=10, profile_low=0, profile_high=1, show_existing=0, frame_type=0, show_frame=1, error_resilient=0
			// 1001 0010 = 0x92
			frame:              []byte{0x92, 0x49, 0x83, 0x42, 0x10, 0x77, 0xF0, 0x43, 0x70},
			wantProfile:        2,
			wantFrameType:      0,
			wantShowFrame:      1,
			wantErrorResilient: 0,
			wantErr:            false,
		},
		{
			name: "keyframe_error_resilient",
			// frame_marker=10, profile=0, show_existing=0, frame_type=0, show_frame=1, error_resilient=1
			// 1000 0011 = 0x83
			frame:              []byte{0x83, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantProfile:        0,
			wantFrameType:      0,
			wantShowFrame:      1,
			wantErrorResilient: 1,
			wantErr:            false,
		},
		{
			name:    "invalid_frame_marker",
			frame:   []byte{0x00, 0x00, 0x00}, // frame_marker = 00, should be 10
			wantErr: true,
		},
		{
			name:    "frame_too_short",
			frame:   []byte{0x82},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, err := DecodeVP9FrameTag(tt.frame)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeVP9FrameTag() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil {
				return
			}
			if tag.Profile != tt.wantProfile {
				t.Errorf("DecodeVP9FrameTag() Profile = %v, want %v", tag.Profile, tt.wantProfile)
			}
			if tag.FrameType != tt.wantFrameType {
				t.Errorf("DecodeVP9FrameTag() FrameType = %v, want %v", tag.FrameType, tt.wantFrameType)
			}
			if tag.ShowFrame != tt.wantShowFrame {
				t.Errorf("DecodeVP9FrameTag() ShowFrame = %v, want %v", tag.ShowFrame, tt.wantShowFrame)
			}
			if tag.ErrorResilientMode != tt.wantErrorResilient {
				t.Errorf("DecodeVP9FrameTag() ErrorResilientMode = %v, want %v", tag.ErrorResilientMode, tt.wantErrorResilient)
			}
		})
	}
}

func TestIsVP9KeyFrame(t *testing.T) {
	tests := []struct {
		name  string
		frame []byte
		want  bool
	}{
		{
			name:  "keyframe",
			frame: []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70},
			want:  true,
		},
		{
			name:  "interframe",
			frame: []byte{0x86, 0x00, 0x00},
			want:  false,
		},
		{
			name:  "invalid_marker",
			frame: []byte{0x00, 0x00, 0x00},
			want:  false,
		},
		{
			name:  "too_short",
			frame: []byte{0x82},
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsVP9KeyFrame(tt.frame)
			if got != tt.want {
				t.Errorf("IsVP9KeyFrame() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetVP9Resolution(t *testing.T) {
	tests := []struct {
		name       string
		frame      []byte
		wantWidth  int
		wantHeight int
		wantErr    bool
	}{
		{
			name: "1920x1080",
			// Profile 0 keyframe, BT601 colorspace, 1920x1080
			frame:      []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70, 0x00},
			wantWidth:  1920,
			wantHeight: 1080,
			wantErr:    false,
		},
		{
			name: "640x480",
			// Profile 0 keyframe, BT601 colorspace, 640x480
			// width_minus_1 = 639 = 0x027F
			// height_minus_1 = 479 = 0x01DF
			frame:      []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x27, 0xF0, 0x1D, 0xF0, 0x00},
			wantWidth:  640,
			wantHeight: 480,
			wantErr:    false,
		},
		{
			name: "1280x720",
			// Profile 0 keyframe, BT601 colorspace, 1280x720
			// width_minus_1 = 1279 = 0x04FF
			// height_minus_1 = 719 = 0x02CF
			frame:      []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x4F, 0xF0, 0x2C, 0xF0, 0x00},
			wantWidth:  1280,
			wantHeight: 720,
			wantErr:    false,
		},
		{
			name:       "interframe_error",
			frame:      []byte{0x86, 0x00, 0x00},
			wantWidth:  0,
			wantHeight: 0,
			wantErr:    true,
		},
		{
			name:       "invalid_sync_code",
			frame:      []byte{0x82, 0x00, 0x00, 0x00, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantWidth:  0,
			wantHeight: 0,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotWidth, gotHeight, err := GetVP9Resolution(tt.frame)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetVP9Resolution() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if gotWidth != tt.wantWidth {
				t.Errorf("GetVP9Resolution() gotWidth = %v, want %v", gotWidth, tt.wantWidth)
			}
			if gotHeight != tt.wantHeight {
				t.Errorf("GetVP9Resolution() gotHeight = %v, want %v", gotHeight, tt.wantHeight)
			}
		})
	}
}

func TestDecodeVP9KeyFrameHead(t *testing.T) {
	tests := []struct {
		name           string
		frame          []byte
		wantWidth      int
		wantHeight     int
		wantColorSpace int
		wantBitDepth   int
		wantErr        bool
	}{
		{
			name: "profile0_bt601",
			// Profile 0, BT601 (001), studio range (0), 1920x1080
			frame:          []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70, 0x00},
			wantWidth:      1920,
			wantHeight:     1080,
			wantColorSpace: VP9ColorSpaceBT601,
			wantBitDepth:   8,
			wantErr:        false,
		},
		{
			name: "profile0_bt709",
			// Profile 0, BT709 (010), studio range (0), 1920x1080
			// color_space(010) color_range(0) = 0100 xxxx = 0x40
			frame:          []byte{0x82, 0x49, 0x83, 0x42, 0x40, 0x77, 0xF0, 0x43, 0x70, 0x00},
			wantWidth:      1920,
			wantHeight:     1080,
			wantColorSpace: VP9ColorSpaceBT709,
			wantBitDepth:   8,
			wantErr:        false,
		},
		{
			name:    "invalid_sync_code",
			frame:   []byte{0x82, 0x00, 0x00, 0x00, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantErr: true,
		},
		{
			name:    "not_keyframe",
			frame:   []byte{0x86, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			head, err := DecodeVP9KeyFrameHead(tt.frame)
			if (err != nil) != tt.wantErr {
				t.Errorf("DecodeVP9KeyFrameHead() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil {
				return
			}
			if head.Width != tt.wantWidth {
				t.Errorf("DecodeVP9KeyFrameHead() Width = %v, want %v", head.Width, tt.wantWidth)
			}
			if head.Height != tt.wantHeight {
				t.Errorf("DecodeVP9KeyFrameHead() Height = %v, want %v", head.Height, tt.wantHeight)
			}
			if head.ColorSpace != tt.wantColorSpace {
				t.Errorf("DecodeVP9KeyFrameHead() ColorSpace = %v, want %v", head.ColorSpace, tt.wantColorSpace)
			}
			if head.BitDepth != tt.wantBitDepth {
				t.Errorf("DecodeVP9KeyFrameHead() BitDepth = %v, want %v", head.BitDepth, tt.wantBitDepth)
			}
		})
	}
}

func TestGetVP9Profile(t *testing.T) {
	tests := []struct {
		name        string
		frame       []byte
		wantProfile int
		wantErr     bool
	}{
		{
			name:        "profile0",
			frame:       []byte{0x82, 0x49, 0x83, 0x42},
			wantProfile: 0,
			wantErr:     false,
		},
		{
			name:        "profile1",
			frame:       []byte{0xA2, 0x49, 0x83, 0x42},
			wantProfile: 1,
			wantErr:     false,
		},
		{
			name:        "profile2",
			frame:       []byte{0x92, 0x49, 0x83, 0x42},
			wantProfile: 2,
			wantErr:     false,
		},
		{
			name: "profile3",
			// profile_low=1, profile_high=1 -> profile=3, then reserved_zero bit
			// 1011 0xxx = 0xB0 + frame type bits
			frame:       []byte{0xB1, 0x49, 0x83, 0x42}, // 1011 0001
			wantProfile: 3,
			wantErr:     false,
		},
		{
			name:    "invalid_marker",
			frame:   []byte{0x00, 0x00, 0x00},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			profile, err := GetVP9Profile(tt.frame)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetVP9Profile() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err != nil {
				return
			}
			if profile != tt.wantProfile {
				t.Errorf("GetVP9Profile() = %v, want %v", profile, tt.wantProfile)
			}
		})
	}
}

func TestParseVP9SuperframeIndex(t *testing.T) {
	tests := []struct {
		name      string
		data      []byte
		wantSizes []int
		wantErr   bool
		wantNil   bool
	}{
		{
			name:    "not_superframe",
			data:    []byte{0x82, 0x49, 0x83, 0x42, 0x00},
			wantNil: true,
		},
		{
			name: "superframe_2_frames_1byte_size",
			// marker = 110 | 001 (2 frames) | 00 (1 byte per size) = 0xC8
			// Frame sizes: 10, 20
			// Index: marker(0xC8) + sizes(0x0A, 0x14) + marker(0xC8)
			data:      []byte{0x00, 0x00, 0xC8, 0x0A, 0x14, 0xC8},
			wantSizes: []int{10, 20},
			wantErr:   false,
		},
		{
			name: "superframe_2_frames_2byte_size",
			// marker = 110 | 001 (2 frames) | 01 (2 bytes per size) = 0xC9
			// Frame sizes: 256 (0x0100), 512 (0x0200)
			// Index: marker(0xC9) + sizes(0x00, 0x01, 0x00, 0x02) + marker(0xC9)
			data:      []byte{0x00, 0x00, 0xC9, 0x00, 0x01, 0x00, 0x02, 0xC9},
			wantSizes: []int{256, 512},
			wantErr:   false,
		},
		{
			name:    "data_too_short",
			data:    []byte{0xC8},
			wantNil: true,
		},
		{
			name:    "mismatched_markers",
			data:    []byte{0x00, 0x00, 0xC9, 0x0A, 0x14, 0xC8}, // markers don't match
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sizes, err := ParseVP9SuperframeIndex(tt.data)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseVP9SuperframeIndex() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantNil {
				if sizes != nil {
					t.Errorf("ParseVP9SuperframeIndex() = %v, want nil", sizes)
				}
				return
			}
			if err != nil {
				return
			}
			if len(sizes) != len(tt.wantSizes) {
				t.Errorf("ParseVP9SuperframeIndex() len = %v, want %v", len(sizes), len(tt.wantSizes))
				return
			}
			for i, size := range sizes {
				if size != tt.wantSizes[i] {
					t.Errorf("ParseVP9SuperframeIndex() sizes[%d] = %v, want %v", i, size, tt.wantSizes[i])
				}
			}
		})
	}
}

func TestGetVP9Resloution_BackwardCompatibility(t *testing.T) {
	// Test that the deprecated function still works
	frame := []byte{0x82, 0x49, 0x83, 0x42, 0x20, 0x77, 0xF0, 0x43, 0x70, 0x00}
	width, height, err := GetVP9Resloution(frame)
	if err != nil {
		t.Errorf("GetVP9Resloution() error = %v", err)
		return
	}
	if width != 1920 {
		t.Errorf("GetVP9Resloution() width = %v, want 1920", width)
	}
	if height != 1080 {
		t.Errorf("GetVP9Resloution() height = %v, want 1080", height)
	}
}
