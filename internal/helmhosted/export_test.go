package helmhosted

// MaxChartYAMLBytes is the largest Chart.yaml read out of an archive.
const MaxChartYAMLBytes = maxChartYAMLBytes

// BuildManifest exposes buildManifest: the manifest of a chart whose config,
// archive and optional provenance file have the given digests and sizes.
func BuildManifest(name, version, configDigest string, configSize int64, chartDigest string, chartSize int64, provDigest string, provSize int64) []byte {
	var prov *blobDesc
	if provDigest != "" {
		prov = &blobDesc{provDigest, provSize}
	}
	return buildManifest(name, version, blobDesc{configDigest, configSize}, blobDesc{chartDigest, chartSize}, prov)
}
