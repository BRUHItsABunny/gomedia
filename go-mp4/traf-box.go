package mp4

func makeTraf(track *mp4track, moofOffset uint64, moofSize uint64) []byte {
	return makeContainer("traf", makeTfhdBox(track, moofOffset), makeTfdtBox(track), makeTrunBoxes(track, moofSize))
}
