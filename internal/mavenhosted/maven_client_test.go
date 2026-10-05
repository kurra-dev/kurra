package mavenhosted_test

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	gradleImage = "gradle:8-jdk21"
	mavenImage  = "maven:3-eclipse-temurin-21"
)

// clientStep is the output and exit status of one step of a script run in a
// client container.
type clientStep struct {
	output string
	rc     int
}

// clientEnv is the Postgres env when a database is available, else the
// in-memory one: a real client run exercises the whole stack once.
func clientEnv(t *testing.T) *env {
	t.Helper()
	if os.Getenv("KURRA_TEST_DATABASE_URL") != "" {
		return newPostgresEnv(t)
	}
	return newEnv(t)
}

// runClient serves a kurra on all interfaces, so the container reaches it as
// host.docker.internal, and runs script in the image. REPO is the hosted
// registry, ADMIN its admin-API prefix and TOKEN a publisher token. It skips when
// docker or the image is missing; it never pulls. Each "step NAME cmd..." of
// the script is returned with its output and exit status.
func runClient(t *testing.T, e *env, image, script string) map[string]clientStep {
	t.Helper()
	steps, _ := runClientLogged(t, e, image, script)
	return steps
}

// loggedRequest is one request the client sent, as the server saw it.
type loggedRequest struct {
	method, path string
	status       int
	conditional  bool // sent If-None-Match or If-Modified-Since
}

// requestLog records the requests a client container sent.
type requestLog struct {
	mu   sync.Mutex
	rows []loggedRequest
}

func (l *requestLog) add(r loggedRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, r)
}

// count returns how many logged requests of the method have a path ending in
// suffix and, when status is non-zero, that status.
func (l *requestLog) count(method, suffix string, status int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.rows {
		if r.method == method && strings.HasSuffix(r.path, suffix) && (status == 0 || r.status == status) {
			n++
		}
	}
	return n
}

// countConditional is count restricted to requests that carried a validator.
func (l *requestLog) countConditional(suffix string, status int) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.rows {
		if r.conditional && strings.HasSuffix(r.path, suffix) && (status == 0 || r.status == status) {
			n++
		}
	}
	return n
}

func (l *requestLog) dump() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	for _, r := range l.rows {
		fmt.Fprintf(&b, "%s %s %d cond=%v\n", r.method, r.path, r.status, r.conditional)
	}
	return b.String()
}

// statusRecorder keeps the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// runClientLogged is runClient that also returns the requests the client sent.
func runClientLogged(t *testing.T, e *env, image, script string) (map[string]clientStep, *requestLog) {
	t.Helper()
	log := &requestLog{}
	if os.Getenv("KURRA_TEST_SKIP_MAVEN_CLIENTS") != "" {
		t.Skip("KURRA_TEST_SKIP_MAVEN_CLIENTS is set")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("the %s image is not available locally", image)
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skipf("cannot listen on all interfaces: %v", err)
	}
	var router http.Handler
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		router.ServeHTTP(rec, r)
		log.add(loggedRequest{
			method: r.Method, path: r.URL.Path, status: rec.status,
			conditional: r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != "",
		})
	}))
	_ = srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	base := fmt.Sprintf("http://host.docker.internal:%d", ln.Addr().(*net.TCPAddr).Port)
	e.deps.BaseURL = base
	router = e.router()

	prelude := `
step() { name="$1"; shift; echo "### BEGIN $name"; "$@" 2>&1; rc=$?; echo "### END $name rc=$rc"; }
mkdir -p /work && cd /work
`
	cmd := exec.Command("docker", "run", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-e", "TOKEN="+tokenA, "-e", "REPO="+base+"/maven/"+hostedSlug, "-e", "BASE="+base,
		"-e", "ADMIN="+base+"/api/v1/tenants/"+e.tenant+"/registries/"+e.hosted,
		"-e", "ADMIN_TOKEN="+tokenAdmin, "-e", "GRADLE_USER_HOME=/tmp/gradle-home",
		image, "bash", "-c", prelude+script)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(12 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatal("client timed out")
	}
	t.Logf("client output:\n%s", out.String())

	steps := map[string]clientStep{}
	re := regexp.MustCompile(`(?s)### BEGIN (\S+)\n(.*?)### END \S+ rc=(\d+)`)
	for _, m := range re.FindAllStringSubmatch(out.String(), -1) {
		var rc int
		_, _ = fmt.Sscanf(m[3], "%d", &rc)
		steps[m[1]] = clientStep{output: m[2], rc: rc}
	}
	return steps, log
}

// expectStep fails the test unless the step ran, exited with want (0 or
// non-zero) and, when contains is set, printed it.
func expectStep(t *testing.T, steps map[string]clientStep, name string, wantOK bool, contains string) {
	t.Helper()
	s, ran := steps[name]
	if !ran {
		t.Errorf("step %s did not run", name)
		return
	}
	if (s.rc == 0) != wantOK {
		t.Errorf("step %s: exit status %d, want success = %v\n%s", name, s.rc, wantOK, s.output)
	}
	if contains != "" && !strings.Contains(s.output, contains) {
		t.Errorf("step %s: output does not contain %q\n%s", name, contains, s.output)
	}
}

// gradleFuncs are the shell functions of the Gradle script. publish writes a
// library project that publishes to REPO with the given token, and resolve a
// project that resolves one coordinate from REPO.
const gradleFuncs = `
publish() { # DIR VERSION TOKEN
  export VERSION=$2 PUBLISH_TOKEN=$3
  mkdir -p $1/src/main/java/acme && cd $1 || return 1
  echo "rootProject.name = 'billing-client'" > settings.gradle
  cat > src/main/java/acme/Hello.java <<'JAVA'
package acme;
public class Hello { public static String hi() { return "hi"; } }
JAVA
  cat > build.gradle <<'GRADLE'
plugins { id 'java-library'; id 'maven-publish' }
group = 'com.acme.client'
version = System.getenv('VERSION')
java { withSourcesJar() }
publishing {
  publications { mavenJava(MavenPublication) { from components.java } }
  repositories {
    maven {
      url = uri(System.getenv('REPO'))
      allowInsecureProtocol = true
      credentials { username = 'ci'; password = System.getenv('PUBLISH_TOKEN') }
    }
  }
}
GRADLE
  gradle --no-daemon -q publish
}
resolve() { # GAV TOKEN
  export GAV=$1 CONSUME_TOKEN=$2
  d=/work/use-$RANDOM; mkdir -p $d && cd $d || return 1
  echo "rootProject.name = 'consumer'" > settings.gradle
  cat > build.gradle <<'GRADLE'
repositories {
  maven {
    url = uri(System.getenv('REPO'))
    allowInsecureProtocol = true
    credentials { username = 'ci'; password = System.getenv('CONSUME_TOKEN') }
  }
}
configurations { c }
dependencies { c System.getenv('GAV') }
tasks.register('resolve') { doLast { configurations.c.files.each { println 'RESOLVED ' + it.name } } }
GRADLE
  # A cache of its own, so an earlier step's download cannot answer for a
  # credential that is refused.
  GRADLE_USER_HOME=/tmp/gradle-home-$RANDOM gradle --no-daemon -q resolve
}
`

// Gradle's maven-publish deploys a release (jar, sources jar, pom and Gradle
// module metadata, each with four checksums, then the metadata) and a snapshot
// twice (timestamped builds with version-level metadata); both become
// available, Gradle resolves them back with credentials and a latest.release
// query reads the generated metadata, and a wrong token is refused.
func TestGradle_PublishAndResolve(t *testing.T) {
	e := clientEnv(t)
	script := gradleFuncs + `
step publish-release publish /work/rel 1.0.0 "$TOKEN"
step republish-release publish /work/rel 1.0.0 "$TOKEN"
step publish-snapshot-1 publish /work/snap 1.1.0-SNAPSHOT "$TOKEN"
step publish-snapshot-2 publish /work/snap 1.1.0-SNAPSHOT "$TOKEN"
step publish-wrong-token publish /work/bad 2.0.0 not-the-token
step resolve-release resolve com.acme.client:billing-client:1.0.0 "$TOKEN"
step resolve-latest resolve com.acme.client:billing-client:latest.release "$TOKEN"
step resolve-snapshot resolve com.acme.client:billing-client:1.1.0-SNAPSHOT "$TOKEN"
step resolve-wrong-token resolve com.acme.client:billing-client:1.0.0 not-the-token
step metadata curl -s -u "ci:$TOKEN" "$REPO/com/acme/client/billing-client/maven-metadata.xml"
step snapshot-metadata curl -s -u "ci:$TOKEN" "$REPO/com/acme/client/billing-client/1.1.0-SNAPSHOT/maven-metadata.xml"
step missing curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" "$REPO/com/acme/client/billing-client/9.9.9/billing-client-9.9.9.jar"
`
	steps := runClient(t, e, gradleImage, script)
	expectStep(t, steps, "publish-release", true, "")
	expectStep(t, steps, "republish-release", true, "")
	expectStep(t, steps, "publish-snapshot-1", true, "")
	expectStep(t, steps, "publish-snapshot-2", true, "")
	expectStep(t, steps, "publish-wrong-token", false, "401")
	expectStep(t, steps, "resolve-release", true, "RESOLVED billing-client-1.0.0.jar")
	expectStep(t, steps, "resolve-latest", true, "RESOLVED billing-client-1.0.0.jar")
	expectStep(t, steps, "resolve-snapshot", true, "RESOLVED billing-client-1.1.0-")
	expectStep(t, steps, "resolve-wrong-token", false, "401")
	expectStep(t, steps, "missing", true, "404")
	expectStep(t, steps, "metadata", true, "<release>1.0.0</release>")
	expectStep(t, steps, "metadata", true, "<version>1.1.0-SNAPSHOT</version>")
	expectStep(t, steps, "snapshot-metadata", true, "<buildNumber>")
	expectStep(t, steps, "snapshot-metadata", true, "<extension>module</extension>")
}

// mavenSettings is a settings.xml with the registry as a mirror (Maven 3.8.1
// and later block plain-http repositories that no mirror covers) and the token
// as the server password.
const mavenDeploySettings = `
mkdir -p /root/.m2
cat > /root/.m2/settings.xml <<XML
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>kurra</mirrorOf><url>${REPO}/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>ci</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
`

const mavenSettings = `
cat > /root/.m2/settings.xml <<XML
<settings>
  <mirrors><mirror><id>kurra</id><mirrorOf>*</mirrorOf><url>${REPO}/</url></mirror></mirrors>
  <servers><server><id>kurra</id><username>ci</username><password>\${env.KURRA_PASSWORD}</password></server></servers>
</settings>
XML
`

// Maven resolves an artifact deployed to the registry as a build extension
// using only settings.xml credentials, and a wrong password does not resolve.
// The artifact is deployed with curl, then promoted by an administrator,
// because a client that never uploads maven-metadata.xml leaves a version
// staged. Maven runs offline from Maven Central.
func TestMaven_ResolvesAnExtensionFromTheRegistry(t *testing.T) {
	e := clientEnv(t)
	script := mavenSettings + `
mkdir -p /root/.m2 /work/ext && cd /work/ext
G=com/acme/ext/ext-lib/1.0
echo 'jar' > /tmp/ext.jar
printf '<project><modelVersion>4.0.0</modelVersion><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></project>' > /tmp/ext.pom
step put-pom curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.pom "$REPO/$G/ext-lib-1.0.pom"
step put-jar curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" -X PUT -T /tmp/ext.jar "$REPO/$G/ext-lib-1.0.jar"
step staged curl -s -o /dev/null -w "%{http_code}" -u "ci:$TOKEN" "$REPO/$G/ext-lib-1.0.jar"
step promote curl -s -o /dev/null -w "%{http_code}" -X POST -H "Authorization: Bearer $ADMIN_TOKEN" "$ADMIN/maven-packages/com.acme.ext/ext-lib/1.0:promote"
cat > pom.xml <<XML
<project><modelVersion>4.0.0</modelVersion><groupId>m</groupId><artifactId>m</artifactId><version>1</version><packaging>pom</packaging>
  <build><extensions><extension><groupId>com.acme.ext</groupId><artifactId>ext-lib</artifactId><version>1.0</version></extension></extensions></build>
</project>
XML
resolve() { KURRA_PASSWORD=$1 mvn -B -q validate && test -f /root/.m2/repository/com/acme/ext/ext-lib/1.0/ext-lib-1.0.jar; }
step resolve-wrong resolve wrong-password
step resolve resolve "$TOKEN"
`
	steps := runClient(t, e, mavenImage, script)
	expectStep(t, steps, "put-pom", true, "201")
	expectStep(t, steps, "put-jar", true, "201")
	expectStep(t, steps, "staged", true, "404")
	expectStep(t, steps, "promote", true, "200")
	expectStep(t, steps, "resolve-wrong", false, "")
	expectStep(t, steps, "resolve", true, "")
}

// mvn deploy:deploy-file of a release and of a snapshot (twice), the way a
// Maven build deploys. It downloads the deploy plugin from Maven Central, so
// it runs only with KURRA_TEST_MAVEN_ONLINE set.
func TestMaven_DeployFile(t *testing.T) {
	if os.Getenv("KURRA_TEST_MAVEN_ONLINE") == "" {
		t.Skip("KURRA_TEST_MAVEN_ONLINE is not set: mvn downloads its deploy plugin from Maven Central")
	}
	e := clientEnv(t)
	script := mavenDeploySettings + `
cd /work
echo 'jar bytes' > /tmp/lib.jar
deploy() { # VERSION TOKEN
  KURRA_PASSWORD=$2 mvn -B -q org.apache.maven.plugins:maven-deploy-plugin:3.1.2:deploy-file \
    -DgroupId=com.acme.mvn -DartifactId=lib -Dversion=$1 -Dpackaging=jar -Dfile=/tmp/lib.jar \
    -DrepositoryId=kurra -Durl="$REPO" -Dclassifier= -DgeneratePom=true
}
step deploy-release deploy 1.0.0 "$TOKEN"
step redeploy-release deploy 1.0.0 "$TOKEN"
step deploy-snapshot-1 deploy 1.1.0-SNAPSHOT "$TOKEN"
step deploy-snapshot-2 deploy 1.1.0-SNAPSHOT "$TOKEN"
step deploy-wrong-token deploy 2.0.0 wrong-password
step metadata curl -s -u "ci:$TOKEN" "$REPO/com/acme/mvn/lib/maven-metadata.xml"
step jar curl -s -u "ci:$TOKEN" "$REPO/com/acme/mvn/lib/1.0.0/lib-1.0.0.jar"
step snapshot-metadata curl -s -u "ci:$TOKEN" "$REPO/com/acme/mvn/lib/1.1.0-SNAPSHOT/maven-metadata.xml"
`
	steps := runClient(t, e, mavenImage, script)
	expectStep(t, steps, "deploy-release", true, "")
	expectStep(t, steps, "redeploy-release", true, "")
	expectStep(t, steps, "deploy-snapshot-1", true, "")
	expectStep(t, steps, "deploy-snapshot-2", true, "")
	expectStep(t, steps, "deploy-wrong-token", false, "401")
	expectStep(t, steps, "metadata", true, "<release>1.0.0</release>")
	expectStep(t, steps, "jar", true, "jar bytes")
	expectStep(t, steps, "snapshot-metadata", true, "<buildNumber>2</buildNumber>")
}

// gradleHeaderFuncs publish and resolve with the token in a Bearer header
// (Gradle's HttpHeaderCredentials) instead of a user name and password.
const gradleHeaderFuncs = `
publish_header() { # DIR VERSION
  export VERSION=$2
  mkdir -p $1/src/main/java/acme && cd $1 || return 1
  echo "rootProject.name = 'bearer-client'" > settings.gradle
  echo 'package acme; public class Hi {}' > src/main/java/acme/Hi.java
  cat > build.gradle <<'GRADLE'
plugins { id 'java-library'; id 'maven-publish' }
group = 'com.acme.bearer'
version = System.getenv('VERSION')
publishing {
  publications { mavenJava(MavenPublication) { from components.java } }
  repositories {
    maven {
      url = uri(System.getenv('REPO'))
      allowInsecureProtocol = true
      credentials(HttpHeaderCredentials) { name = 'Authorization'; value = 'Bearer ' + System.getenv('TOKEN') }
      authentication { header(HttpHeaderAuthentication) }
    }
  }
}
GRADLE
  gradle --no-daemon -q publish
}
resolve_header() { # GAV [gradle flags]
  export GAV=$1; shift
  d=/work/use-$RANDOM; mkdir -p $d && cd $d || return 1
  echo "rootProject.name = 'consumer'" > settings.gradle
  cat > build.gradle <<'GRADLE'
repositories {
  maven {
    url = uri(System.getenv('REPO'))
    allowInsecureProtocol = true
    credentials(HttpHeaderCredentials) { name = 'Authorization'; value = 'Bearer ' + System.getenv('TOKEN') }
    authentication { header(HttpHeaderAuthentication) }
  }
}
configurations { c }
dependencies { c System.getenv('GAV') }
tasks.register('resolve') { doLast { configurations.c.files.each { println 'RESOLVED ' + it.name } } }
GRADLE
  # The same cache for both resolutions, so the second one revalidates what
  # the first one stored.
  GRADLE_USER_HOME=/tmp/gradle-home-bearer gradle --no-daemon -q "$@" resolve
}
`

// Gradle publishes and resolves with the token in a Bearer header, and a
// refreshing resolution revalidates what it cached with the validators the
// registry sent: the generated metadata and the files answer 304 to the
// conditional requests Gradle sends.
func TestGradle_BearerHeaderAndRevalidation(t *testing.T) {
	e := clientEnv(t)
	script := gradleHeaderFuncs + `
step publish publish_header /work/bearer 1.0.0
step resolve resolve_header com.acme.bearer:bearer-client:latest.release
step refresh resolve_header com.acme.bearer:bearer-client:latest.release --refresh-dependencies
`
	steps, log := runClientLogged(t, e, gradleImage, script)
	expectStep(t, steps, "publish", true, "")
	expectStep(t, steps, "resolve", true, "RESOLVED bearer-client-1.0.0.jar")
	expectStep(t, steps, "refresh", true, "RESOLVED bearer-client-1.0.0.jar")

	// The Bearer header is sent preemptively: no request was challenged.
	if n := log.count("GET", "", http.StatusUnauthorized) + log.count("PUT", "", http.StatusUnauthorized) + log.count("HEAD", "", http.StatusUnauthorized); n != 0 {
		t.Errorf("%d requests were answered 401 although the header carried the token\n%s", n, log.dump())
	}
	// The refresh asks with HEAD (Gradle compares the checksum headers it
	// gets back) and does not download the jar a second time.
	const jar = "/bearer-client-1.0.0.jar"
	if got := log.count("GET", jar, http.StatusOK); got != 1 {
		t.Errorf("the jar was downloaded %d times, want 1\n%s", got, log.dump())
	}
	if got := log.count("HEAD", jar, http.StatusOK); got < 1 {
		t.Errorf("the refresh sent no HEAD for the jar\n%s", log.dump())
	}
	if got := log.count("HEAD", "/maven-metadata.xml", http.StatusOK); got < 1 {
		t.Errorf("the refresh sent no HEAD for the metadata\n%s", log.dump())
	}
}
