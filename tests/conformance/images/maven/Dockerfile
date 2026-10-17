# Build context: tests/conformance/images/maven
# The official Maven image already has curl and the JDK tools. A scenario's
# registry is a mirror of every repository, so Maven would fetch its deploy
# plugin from it too; the plugin is resolved here, once, into a seed
# repository the adapter copies into the client's local repository. Without
# the markers that tie an artifact to the repository it came from, Maven
# takes the seeded plugin as installed locally.
FROM maven:3.10
RUN mkdir -p /work /opt/m2-seed /tmp/seed \
    && cd /tmp/seed \
    && echo seed > marker.txt && jar cf seed.jar marker.txt \
    && mvn -B -ntp -Dmaven.repo.local=/opt/m2-seed \
        org.apache.maven.plugins:maven-deploy-plugin:3.1.4:deploy-file \
        -Dfile=seed.jar -DgroupId=seed -DartifactId=seed -Dversion=1 \
        -Durl=file:///tmp/seed/repo \
    && find /opt/m2-seed -name _remote.repositories -delete \
    && rm -rf /tmp/seed
