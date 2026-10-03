package mavenhosted_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const (
	snapDir   = gaDir + "1.0-SNAPSHOT/"
	snapMeta  = snapDir + "maven-metadata.xml"
	snapStamp = "20260101.100000"
)

// snapshotMetadata is the version-level maven-metadata.xml Maven uploads
// after a snapshot build.
func snapshotMetadata(stamp string, number int) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><metadata modelVersion="1.1.0"><groupId>%s</groupId><artifactId>%s</artifactId><version>1.0-SNAPSHOT</version><versioning><snapshot><timestamp>%s</timestamp><buildNumber>%d</buildNumber></snapshot><lastUpdated>%s</lastUpdated></versioning></metadata>`,
		groupID, artifact, stamp, number, strings.ReplaceAll(stamp, ".", "")))
}

func snapFile(stamp string, number int, suffix string) string {
	return fmt.Sprintf("%sbilling-1.0-%s-%d%s", snapDir, stamp, number, suffix)
}

// mvn deploy of a snapshot: timestamped files, then the version-level
// metadata naming the build, then the artifact-level metadata. The build is
// invisible until its metadata arrives, and the version-level document serves
// the latest ready build as a unit.
func TestSnapshot_BuildIsCommittedByItsMetadata(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		requireStatus(t, get(router, hostedURL+"/"+snapMeta), http.StatusNotFound)

		mustPut(t, router, snapFile(snapStamp, 1, ".pom"), []byte("<project/>"))
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-1"))
		mustPut(t, router, snapFile(snapStamp, 1, "-sources.jar"), []byte("src-1"))
		sha1Hex, _, _, _ := sums([]byte("jar-1"))
		mustPut(t, router, snapFile(snapStamp, 1, ".jar.sha1"), []byte(sha1Hex))
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+snapMeta), http.StatusNotFound)

		rec := put(router, hostedURL+"/"+snapMeta, tokenA, snapshotMetadata(snapStamp, 1))
		requireStatus(t, rec, http.StatusCreated)
		if !strings.Contains(rec.Body.String(), "snapshot build available") {
			t.Errorf("body = %q", rec.Body.String())
		}
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusOK)

		doc := readMetadata(t, router, snapMeta)
		if doc.GroupID != groupID || doc.ArtifactID != artifact || doc.Version != "1.0-SNAPSHOT" ||
			doc.Versioning.Snapshot.Timestamp != snapStamp || doc.Versioning.Snapshot.BuildNumber != 1 || doc.Versioning.LastUpdated != "20260101100000" {
			t.Fatalf("version-level metadata = %+v", doc)
		}
		got := map[string]string{}
		for _, sv := range doc.Versioning.SnapshotVersions {
			got[sv.Classifier+"/"+sv.Extension] = sv.Value + "@" + sv.Updated
		}
		want := map[string]string{
			"/jar": "1.0-" + snapStamp + "-1@20260101100000", "/pom": "1.0-" + snapStamp + "-1@20260101100000",
			"sources/jar": "1.0-" + snapStamp + "-1@20260101100000",
		}
		if len(got) != len(want) {
			t.Fatalf("snapshotVersions = %v, want %v", got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("snapshotVersion %s = %q, want %q", k, got[k], v)
			}
		}

		// The artifact-level metadata lists the snapshot.
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0-SNAPSHOT"))
		art := readMetadata(t, router, gaDir+"maven-metadata.xml")
		if len(art.Versioning.Versions) != 1 || art.Versioning.Versions[0] != "1.0-SNAPSHOT" || art.Versioning.Release != "" || art.Versioning.Latest != "1.0-SNAPSHOT" {
			t.Fatalf("artifact metadata = %+v", art.Versioning)
		}
	})
}

// A second build stays invisible while it is uploaded: the version-level
// document keeps naming the first until the second is committed, and both
// builds' files stay served.
func TestSnapshot_BuildInFlightNeverMixesWithThePreviousOne(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, snapFile(snapStamp, 1, ".pom"), []byte("<project/>"))
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-1"))
		mustPut(t, router, snapMeta, snapshotMetadata(snapStamp, 1))

		const stamp2 = "20260102.090000"
		mustPut(t, router, snapFile(stamp2, 2, ".pom"), []byte("<project>2</project>"))
		mustPut(t, router, snapFile(stamp2, 2, ".jar"), []byte("jar-2"))
		requireStatus(t, get(router, hostedURL+"/"+snapFile(stamp2, 2, ".jar")), http.StatusNotFound)
		if doc := readMetadata(t, router, snapMeta); doc.Versioning.Snapshot.BuildNumber != 1 {
			t.Fatalf("version-level metadata names build %d while build 2 is in flight", doc.Versioning.Snapshot.BuildNumber)
		}

		mustPut(t, router, snapMeta, snapshotMetadata(stamp2, 2))
		doc := readMetadata(t, router, snapMeta)
		if doc.Versioning.Snapshot.BuildNumber != 2 || doc.Versioning.Snapshot.Timestamp != stamp2 {
			t.Fatalf("version-level metadata = %+v, want build 2", doc.Versioning.Snapshot)
		}
		for _, v := range doc.Versioning.SnapshotVersions {
			if !strings.Contains(v.Value, stamp2) {
				t.Errorf("snapshotVersion %+v mixes in the previous build", v)
			}
		}
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+snapFile(stamp2, 2, ".jar")), http.StatusOK)
	})
}

// Two builds with the same number but different timestamps are two builds; a
// finished build's files never change.
func TestSnapshot_BuildNumberCollision(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		const other = "20260101.110000"
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-a"))
		mustPut(t, router, snapMeta, snapshotMetadata(snapStamp, 1))
		// Same build number, another timestamp: a different build.
		requireStatus(t, put(router, hostedURL+"/"+snapFile(other, 1, ".jar"), tokenB, []byte("jar-b")), http.StatusCreated)
		requireStatus(t, put(router, hostedURL+"/"+snapMeta, tokenB, snapshotMetadata(other, 1)), http.StatusCreated)
		if doc := readMetadata(t, router, snapMeta); doc.Versioning.Snapshot.Timestamp != other {
			t.Fatalf("latest build = %+v, want the later promotion", doc.Versioning.Snapshot)
		}
		// A published build's files are immutable.
		requireStatus(t, put(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar"), tokenA, []byte("changed")), http.StatusConflict)
	})
}

// Only the principal that deployed a build commits it, and the metadata must
// name a build that has files and the version its path says.
func TestSnapshot_MetadataValidation(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-1"))

		requireStatus(t, put(router, hostedURL+"/"+snapMeta, tokenB, snapshotMetadata(snapStamp, 1)), http.StatusConflict)
		rec := put(router, hostedURL+"/"+snapMeta, tokenA, snapshotMetadata("20260105.000000", 7))
		requireStatus(t, rec, http.StatusBadRequest)
		if !strings.Contains(rec.Body.String(), "no files of this snapshot build") {
			t.Errorf("body = %q", rec.Body.String())
		}
		wrong := strings.Replace(string(snapshotMetadata(snapStamp, 1)), "<version>1.0-SNAPSHOT</version>", "<version>2.0-SNAPSHOT</version>", 1)
		requireStatus(t, put(router, hostedURL+"/"+snapMeta, tokenA, []byte(wrong)), http.StatusBadRequest)
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusNotFound)
		requireStatus(t, put(router, hostedURL+"/"+snapMeta, tokenA, snapshotMetadata(snapStamp, 1)), http.StatusCreated)
	})
}

// Files named with the literal -SNAPSHOT (a non-unique snapshot) are mutable:
// the last write wins and is served at once.
func TestSnapshot_NonUniqueFilesAreMutable(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		jar := snapDir + "billing-1.0-SNAPSHOT.jar"
		mustPut(t, router, jar, []byte("first"))
		mustPut(t, router, gaDir+"maven-metadata.xml", artifactMetadata("1.0-SNAPSHOT"))
		if got := get(router, hostedURL+"/"+jar).Body.String(); got != "first" {
			t.Fatalf("jar = %q", got)
		}
		requireStatus(t, put(router, hostedURL+"/"+jar, tokenB, []byte("second")), http.StatusCreated)
		if got := get(router, hostedURL+"/"+jar).Body.String(); got != "second" {
			t.Fatalf("jar = %q after the overwrite, want the last write", got)
		}
	})
}

// A snapshot is ordinary mutable content: removing it deletes it, and the same
// version can be deployed again.
func TestSnapshot_RemovalIsAnOrdinaryDelete(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-1"))
		mustPut(t, router, snapMeta, snapshotMetadata(snapStamp, 1))
		rec := adminRequest(router, http.MethodDelete, adminPackages(e)+"/com.acme/billing/1.0-SNAPSHOT", tokenAdmin)
		requireStatus(t, rec, http.StatusNoContent)
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusNotFound)
		requireStatus(t, get(router, hostedURL+"/"+snapMeta), http.StatusNotFound)

		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-again"))
		mustPut(t, router, snapMeta, snapshotMetadata(snapStamp, 1))
		if got := get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")).Body.String(); got != "jar-again" {
			t.Fatalf("jar = %q", got)
		}
	})
}

// An administrator can promote a snapshot whose publisher never sent the
// version-level metadata: every staged build becomes available.
func TestSnapshot_AdminPromotesStagedBuilds(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		router := e.router()
		mustPut(t, router, snapFile(snapStamp, 1, ".jar"), []byte("jar-1"))
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusNotFound)
		requireStatus(t, adminRequest(router, http.MethodPost, adminPackages(e)+"/com.acme/billing/1.0-SNAPSHOT:promote", tokenAdmin), http.StatusOK)
		requireStatus(t, get(router, hostedURL+"/"+snapFile(snapStamp, 1, ".jar")), http.StatusOK)
		if doc := readMetadata(t, router, snapMeta); doc.Versioning.Snapshot.BuildNumber != 1 {
			t.Fatalf("version-level metadata = %+v", doc.Versioning)
		}
	})
}
