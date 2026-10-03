package mavenhosted_test

import "testing"

// Real Gradle against a release an administrator removes, restores and purges:
// a pinned resolution from a clean cache fails while the release is removed,
// works again after the restore and fails for good after the purge, and a
// publish of the removed version is refused throughout.
func TestGradle_RemoveRestorePurge(t *testing.T) {
	e := clientEnv(t)
	script := gradleFuncs + `
GA=com.acme.client/billing-client/1.0.0
step publish publish /work/rel 1.0.0 "$TOKEN"
step resolve-before resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
step remove curl -s -o /dev/null -w "%{http_code}" -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$GA"
step resolve-removed resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
step jar-removed curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" "$REPO/com/acme/client/billing-client/1.0.0/billing-client-1.0.0.jar"
step metadata-removed curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" "$REPO/com/acme/client/billing-client/maven-metadata.xml"
step publish-removed publish /work/rel 1.0.0 "$TOKEN"
step restore curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$GA:restore"
step resolve-restored resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
step remove-again curl -s -o /dev/null -w "%{http_code}" -X DELETE -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$GA"
step purge curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$GA:purge"
step resolve-purged resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
step restore-purged curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$GA:restore"
step publish-purged publish /work/rel 1.0.0 "$TOKEN"
`
	steps := runClient(t, e, gradleImage, script)
	expectStep(t, steps, "publish", true, "")
	expectStep(t, steps, "resolve-before", true, "RESOLVED billing-client-1.0.0.jar")
	expectStep(t, steps, "remove", true, "204")
	expectStep(t, steps, "resolve-removed", false, "")
	expectStep(t, steps, "jar-removed", true, "404")
	expectStep(t, steps, "metadata-removed", true, "404")
	expectStep(t, steps, "publish-removed", false, "409")
	expectStep(t, steps, "restore", true, "200")
	expectStep(t, steps, "resolve-restored", true, "RESOLVED billing-client-1.0.0.jar")
	expectStep(t, steps, "remove-again", true, "204")
	expectStep(t, steps, "purge", true, "200")
	expectStep(t, steps, "resolve-purged", false, "")
	expectStep(t, steps, "restore-purged", true, "409")
	expectStep(t, steps, "publish-purged", false, "409")
}

// Real Maven resolving a build extension an administrator removes, restores and
// purges, from a clean local repository each time.
func TestMaven_RemoveRestorePurge(t *testing.T) {
	e := clientEnv(t)
	script := mavenSettings + `
mkdir -p /work/ext && cd /work/ext
GA=com.acme.ext/ext-lib/1.0
G=com/acme/ext/ext-lib/1.0
echo 'jar' > /tmp/ext.jar
printf '<project><modelVersion>4.0.0</modelVersion><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></project>' > /tmp/ext.pom
admin() { curl -s -o /dev/null -w "%{http_code}" -X "$1" -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/$2"; }
cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></extension></extensions></build>
</project>
XML
resolve() { rm -rf /root/.m2/repository; KURRA_PASSWORD=$TOKEN mvn -B -q validate && test -f /root/.m2/repository/com/acme/ext/ext-lib/1.0/ext-lib-1.0.jar; }
step put-pom curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.pom "$REPO/$G/ext-lib-1.0.pom"
step put-jar curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.jar "$REPO/$G/ext-lib-1.0.jar"
step promote admin POST "$GA:promote"
step resolve-before resolve
step remove admin DELETE "$GA"
step resolve-removed resolve
step put-removed curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.jar "$REPO/$G/ext-lib-1.0.jar"
step restore admin POST "$GA:restore"
step resolve-restored resolve
step remove-again admin DELETE "$GA"
step purge admin POST "$GA:purge"
step resolve-purged resolve
step restore-purged admin POST "$GA:restore"
step put-purged curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.jar "$REPO/$G/ext-lib-1.0.jar"
`
	steps := runClient(t, e, mavenImage, script)
	expectStep(t, steps, "put-pom", true, "201")
	expectStep(t, steps, "put-jar", true, "201")
	expectStep(t, steps, "promote", true, "200")
	expectStep(t, steps, "resolve-before", true, "")
	expectStep(t, steps, "remove", true, "204")
	expectStep(t, steps, "resolve-removed", false, "")
	expectStep(t, steps, "put-removed", true, "409")
	expectStep(t, steps, "restore", true, "200")
	expectStep(t, steps, "resolve-restored", true, "")
	expectStep(t, steps, "remove-again", true, "204")
	expectStep(t, steps, "purge", true, "200")
	expectStep(t, steps, "resolve-purged", false, "")
	expectStep(t, steps, "restore-purged", true, "409")
	expectStep(t, steps, "put-purged", true, "409")
}
