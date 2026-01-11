package webm

// WebM/Matroska Element IDs
// Based on Matroska specification: https://www.matroska.org/technical/elements.html

// EBML Header Elements
const (
	IDEBMLHeader         uint32 = 0x1A45DFA3
	IDEBMLVersion        uint32 = 0x4286
	IDEBMLReadVersion    uint32 = 0x42F7
	IDEBMLMaxIDLength    uint32 = 0x42F2
	IDEBMLMaxSizeLength  uint32 = 0x42F3
	IDDocType            uint32 = 0x4282
	IDDocTypeVersion     uint32 = 0x4287
	IDDocTypeReadVersion uint32 = 0x4285
)

// Segment and Top-Level Elements
const (
	IDSegment  uint32 = 0x18538067
	IDSeekHead uint32 = 0x114D9B74
	IDInfo     uint32 = 0x1549A966
	IDTracks   uint32 = 0x1654AE6B
	IDCluster  uint32 = 0x1F43B675
	IDCues     uint32 = 0x1C53BB6B
	IDTags     uint32 = 0x1254C367
	IDChapters uint32 = 0x1043A770
)

// SeekHead Elements
const (
	IDSeek         uint32 = 0x4DBB
	IDSeekID       uint32 = 0x53AB
	IDSeekPosition uint32 = 0x53AC
)

// Info Elements
const (
	IDTimestampScale  uint32 = 0x2AD7B1 // TimecodeScale
	IDDuration        uint32 = 0x4489
	IDDateUTC         uint32 = 0x4461
	IDTitle           uint32 = 0x7BA9
	IDMuxingApp       uint32 = 0x4D80
	IDWritingApp      uint32 = 0x5741
	IDSegmentUID      uint32 = 0x73A4
	IDSegmentFilename uint32 = 0x7384
)

// Track Elements
const (
	IDTrackEntry      uint32 = 0xAE
	IDTrackNumber     uint32 = 0xD7
	IDTrackUID        uint32 = 0x73C5
	IDTrackType       uint32 = 0x83
	IDFlagEnabled     uint32 = 0xB9
	IDFlagDefault     uint32 = 0x88
	IDFlagForced      uint32 = 0x55AA
	IDFlagLacing      uint32 = 0x9C
	IDDefaultDuration uint32 = 0x23E383
	IDName            uint32 = 0x536E
	IDLanguage        uint32 = 0x22B59C
	IDCodecID         uint32 = 0x86
	IDCodecPrivate    uint32 = 0x63A2
	IDCodecName       uint32 = 0x258688
	IDCodecDelay      uint32 = 0x56AA
	IDSeekPreRoll     uint32 = 0x56BB
)

// Video Elements
const (
	IDVideo           uint32 = 0xE0
	IDFlagInterlaced  uint32 = 0x9A
	IDStereoMode      uint32 = 0x53B8
	IDAlphaMode       uint32 = 0x53C0
	IDPixelWidth      uint32 = 0xB0
	IDPixelHeight     uint32 = 0xBA
	IDPixelCropBottom uint32 = 0x54AA
	IDPixelCropTop    uint32 = 0x54BB
	IDPixelCropLeft   uint32 = 0x54CC
	IDPixelCropRight  uint32 = 0x54DD
	IDDisplayWidth    uint32 = 0x54B0
	IDDisplayHeight   uint32 = 0x54BA
	IDDisplayUnit     uint32 = 0x54B2
	IDAspectRatioType uint32 = 0x54B3
	IDColourSpace     uint32 = 0x2EB524
	IDColour          uint32 = 0x55B0
)

// Colour Elements
const (
	IDMatrixCoefficients      uint32 = 0x55B1
	IDBitsPerChannel          uint32 = 0x55B2
	IDChromaSubsamplingHorz   uint32 = 0x55B3
	IDChromaSubsamplingVert   uint32 = 0x55B4
	IDCbSubsamplingHorz       uint32 = 0x55B5
	IDCbSubsamplingVert       uint32 = 0x55B6
	IDChromaSitingHorz        uint32 = 0x55B7
	IDChromaSitingVert        uint32 = 0x55B8
	IDRange                   uint32 = 0x55B9
	IDTransferCharacteristics uint32 = 0x55BA
	IDPrimaries               uint32 = 0x55BB
	IDMaxCLL                  uint32 = 0x55BC
	IDMaxFALL                 uint32 = 0x55BD
)

// Audio Elements
const (
	IDAudio                   uint32 = 0xE1
	IDSamplingFrequency       uint32 = 0xB5
	IDOutputSamplingFrequency uint32 = 0x78B5
	IDChannels                uint32 = 0x9F
	IDBitDepth                uint32 = 0x6264
)

// Cluster Elements
const (
	IDTimestamp      uint32 = 0xE7 // Timecode in older specs
	IDSilentTracks   uint32 = 0x5854
	IDPosition       uint32 = 0xA7
	IDPrevSize       uint32 = 0xAB
	IDSimpleBlock    uint32 = 0xA3
	IDBlockGroup     uint32 = 0xA0
	IDBlock          uint32 = 0xA1
	IDBlockAdditions uint32 = 0x75A1
	IDBlockDuration  uint32 = 0x9B
	IDReferenceBlock uint32 = 0xFB
	IDDiscardPadding uint32 = 0x75A2
)

// Cues Elements
const (
	IDCuePoint            uint32 = 0xBB
	IDCueTime             uint32 = 0xB3
	IDCueTrackPositions   uint32 = 0xB7
	IDCueTrack            uint32 = 0xF7
	IDCueClusterPosition  uint32 = 0xF1
	IDCueRelativePosition uint32 = 0xF0
	IDCueDuration         uint32 = 0xB2
	IDCueBlockNumber      uint32 = 0x5378
)

// Tags Elements
const (
	IDTag       uint32 = 0x7373
	IDTargets   uint32 = 0x63C0
	IDSimpleTag uint32 = 0x67C8
	IDTagName   uint32 = 0x45A3
	IDTagString uint32 = 0x4487
	IDTagBinary uint32 = 0x4485
)

// Track Types
const (
	TrackTypeVideo    uint8 = 1
	TrackTypeAudio    uint8 = 2
	TrackTypeComplex  uint8 = 3
	TrackTypeLogo     uint8 = 16
	TrackTypeSubtitle uint8 = 17
	TrackTypeButtons  uint8 = 18
	TrackTypeControl  uint8 = 32
	TrackTypeMetadata uint8 = 33
)

// Codec IDs for WebM
const (
	CodecIDVP8    = "V_VP8"
	CodecIDVP9    = "V_VP9"
	CodecIDAV1    = "V_AV1"
	CodecIDVorbis = "A_VORBIS"
	CodecIDOpus   = "A_OPUS"
)

// Default values
const (
	DefaultTimestampScale = 1000000 // 1 millisecond in nanoseconds
	WebMDocType           = "webm"
	MatroskaDocType       = "matroska"
)

// Block flags
const (
	BlockFlagKeyframe    = 0x80
	BlockFlagInvisible   = 0x08
	BlockFlagDiscardable = 0x01
)

// Lacing types
const (
	LacingNone  = 0
	LacingXiph  = 1
	LacingFixed = 2
	LacingEBML  = 3
)
