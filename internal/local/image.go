package local

import (
	"cmp"
	"context"
	_ "embed" // for the base image
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// base is Errand's own image, for a job without an image.
//
//go:embed base.Dockerfile
var base string

const (
	dockerImage = "docker:29.10.2-dind" // has the client too
	toolsDir    = "/errand/tools/"
)

// A tool is built in a stage of its own and copied into the job's image, so Docker
// keeps each one for every image that wants it.
//
// ponytail: these recipes stand in for the tool images of issue 28. Once those are
// published, a recipe becomes "FROM <image>", and the rest stays.
type tool struct {
	// from is the image the recipe starts from. The default is Ubuntu with curl.
	from string
	// recipe is a script that fills /out. $version, $x64 (x64 or arm64), $amd64
	// (amd64 or arm64) and $dir (where the tool will be) are set.
	recipe string
	// path has the directories for PATH, below /out. The default is bin.
	path string
	// env has more variables, where @ is the tool's directory.
	env []string
	// file and pattern say where the repository has the version.
	file    string
	pattern *regexp.Regexp
}

const (
	ubuntu = "ubuntu:26.04"
	golang = "golang:1.27"
)

func goInstall(module string) tool {
	return tool{from: golang, recipe: "GOBIN=/out/bin CGO_ENABLED=0 go install -trimpath " + module + "@v$version"}
}

var catalog = map[string]tool{
	"docker": { // comes with access to a daemon; the version is that of the daemon
		from:   dockerImage,
		recipe: `mkdir -p /out/bin && cp "$(command -v docker)" /out/bin/`,
	},
	"flutter": {
		recipe: `git clone --quiet --depth 1 --branch "$version" https://github.com/flutter/flutter.git /out
			/out/bin/flutter --version && chmod -R a+rwX /out`,
		path:    "bin bin/cache/dart-sdk/bin",
		env:     []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=@"},
		file:    "pubspec.yaml",
		pattern: regexp.MustCompile(`(?m)^[ \t]+flutter:[ \t]*["']?(\d+\.\d+\.\d+[^\s"'#]*)`),
	},
	"go": {
		recipe: `case "$version" in *.*.*) ;; *) version="$version.0" ;; esac
			file="go$version.linux-$amd64.tar.gz"
			curl -fsSLO "https://dl.google.com/go/$file"
			echo "$(curl -fsSL "https://dl.google.com/go/$file.sha256")  $file" | sha256sum -c -
			tar -xzf "$file" -C /out --strip-components=1`,
		file:    "go.mod",
		pattern: regexp.MustCompile(`(?m)^(?:toolchain[ \t]+go|go[ \t]+)(\d+\.\d+(?:\.\d+)?)[ \t]*(?://.*)?$`),
	},
	"golangci-lint": goInstall("github.com/golangci/golangci-lint/v2/cmd/golangci-lint"),
	"goreleaser":    goInstall("github.com/goreleaser/goreleaser/v2"),
	"govulncheck":   goInstall("golang.org/x/vuln/cmd/govulncheck"),
	"java": {
		recipe: `curl -fsSL "https://api.adoptium.net/v3/binary/latest/$version/ga/linux/$(echo $x64 | sed s/arm64/aarch64/)/jdk/hotspot/normal/eclipse" |
			tar -xz -C /out --strip-components=1`,
		env: []string{"JAVA_HOME=@"},
	},
	"node": {
		recipe: `case "$version" in *.*.*) dir="v$version" ;; *) dir="latest-v$version.x" ;; esac
			sum=$(curl -fsSL "https://nodejs.org/dist/$dir/SHASUMS256.txt" | grep -- "-linux-$x64.tar.xz$")
			curl -fsSLO "https://nodejs.org/dist/$dir/${sum##* }"
			echo "$sum" | sha256sum -c -
			tar -xJf "${sum##* }" -C /out --strip-components=1`,
		file:    ".nvmrc",
		pattern: regexp.MustCompile(`(?m)^[ \t]*v?(\d+(?:\.\d+\.\d+)?)[ \t]*$`),
	},
	// Its programs need libraries that the job's image may not have, or has in
	// another version. So each runs with the ones it came with.
	"postgres-client": {
		from: "postgres:$version",
		recipe: `mkdir -p /out/bin /out/lib /out/libexec
			cp "$(ldd /bin/sh | grep -o '/[^ ]*ld-linux[^ ]*')" /out/lib/loader
			for name in psql pg_dump pg_dumpall pg_restore pg_isready pg_basebackup pgbench \
				createdb dropdb createuser dropuser clusterdb reindexdb vacuumdb; do
				program=$(readlink -f "$(dirname "$(readlink -f "$(command -v postgres)")")/$name")
				cp "$program" /out/libexec/
				ldd "$program" | grep -o '=> /[^ ]*' | cut -c 4- | xargs -I {} cp -Ln {} /out/lib/ || true
				printf '#!/bin/sh\nd=%s\nexec "$d/lib/loader" --argv0 "$d/bin/%s" --library-path "$d/lib" "$d/libexec/%s" "$@"\n' \
					"$dir" "$name" "$name" > "/out/bin/$name"
				chmod +x "/out/bin/$name"
			done`,
	},
	"sqlc": {
		recipe: `mkdir /out/bin
			curl -fsSL "https://downloads.sqlc.dev/sqlc_${version}_linux_$amd64.tar.gz" | tar -xz -C /out/bin sqlc`,
	},
	"swag": goInstall("github.com/swaggo/swag/cmd/swag"),
}

var toolVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]*$`)

// toolVersions gives every tool its version, from the repository where the manifest
// has none.
func toolVersions(tools []string, file func(name string) (string, error)) ([]string, error) {
	var all []string
	for _, entry := range tools {
		name, version, found := strings.Cut(entry, "@")
		t, known := catalog[name]
		if !known || name == "docker" {
			names := slices.DeleteFunc(slices.Sorted(maps.Keys(catalog)), func(name string) bool { return name == "docker" })
			return nil, fmt.Errorf("errand run cannot install the tool %q, only %s; use an image that has it, or --here", name, strings.Join(names, ", "))
		}
		if !found {
			text, err := file(t.file)
			if err != nil {
				return nil, fmt.Errorf("%s has no version, and the repository has no %s; write %s@<version>", name, t.file, name)
			}
			// A toolchain line in go.mod comes after the go line, and replaces it.
			matches := t.pattern.FindAllStringSubmatch(text, -1)
			if len(matches) == 0 {
				return nil, fmt.Errorf("%s has no version, and %s does not say an exact one; write %s@<version>", name, t.file, name)
			}
			version = matches[len(matches)-1][1]
		}
		version = strings.TrimPrefix(version, "v")
		if !toolVersion.MatchString(version) {
			return nil, fmt.Errorf("cannot use %q as a version of %s", version, name)
		}
		all = append(all, name+"@"+version)
	}
	return all, nil
}

// dockerfile makes a job's image from its image and its tools. arch is amd64 or arm64.
func dockerfile(image string, tools []string, arch string) string {
	var b, end strings.Builder
	var search []string
	fmt.Fprintf(&b, "FROM %s AS download\nRUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl git unzip xz-utils\n", ubuntu)
	x64 := strings.ReplaceAll(arch, "amd64", "x64")
	for i, entry := range tools {
		name, version, _ := strings.Cut(entry, "@")
		t := catalog[name]
		dir := toolsDir + name
		from := strings.ReplaceAll(cmp.Or(t.from, "download"), "$version", version)
		script := fmt.Sprintf("set -e; mkdir -p /out; cd /tmp; version=%s x64=%s amd64=%s dir=%s\n%s", version, x64, arch, dir, t.recipe)
		fmt.Fprintf(&b, "FROM %s AS tool%d\nRUN %s\n", from, i, shellForm(script))
		fmt.Fprintf(&end, "COPY --from=tool%d /out %s\n", i, dir)
		for _, path := range strings.Fields(cmp.Or(t.path, "bin")) {
			search = append(search, dir+"/"+path)
		}
		for _, variable := range t.env {
			fmt.Fprintf(&end, "ENV %s\n", strings.ReplaceAll(variable, "@", dir))
		}
	}
	if image == "" {
		b.WriteString(base)
	} else {
		fmt.Fprintf(&b, "FROM %s\n", image)
	}
	b.WriteString(end.String())
	if len(search) > 0 {
		fmt.Fprintf(&b, "ENV PATH=%s:${PATH:-/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin}\n", strings.Join(search, ":"))
	}
	return b.String()
}

// shellForm writes a script as the one line that RUN takes, for any builder.
func shellForm(script string) string {
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode([]string{"/bin/sh", "-c", script})
	return strings.TrimSpace(b.String())
}

// buildImage returns the image to start a job from, and builds it if need be. say
// is called before something that takes long.
func (d *docker) buildImage(ctx context.Context, image string, tools []string, arch string, say func(string)) (string, error) {
	id := ""
	if image != "" { // a new image of the same name needs a new build
		var err error
		if id, err = d.pull(ctx, image, arch, say); err != nil {
			return "", err
		}
	}
	text := dockerfile(image, tools, arch)
	tag := "errand-job:" + shortHash(arch+"\n"+id+"\n"+text)
	if d.hasImage(ctx, tag, arch) {
		return tag, nil
	}
	what := "building an image"
	if image == "" {
		what = "building Errand's base image"
	}
	if len(tools) > 0 {
		what += " with " + strings.Join(tools, ", ")
	}
	say(what + "; the first time takes a while")
	cmd := d.command(ctx, "build", "--progress", "plain", "--load", "--platform", "linux/"+arch, "--tag", tag, "-")
	cmd.Stdin = strings.NewReader(text)
	// Someone's own builder may run in a container, which does not see local images.
	if current, err := output(d.command(ctx, "context", "show")); err == nil {
		cmd.Env = append(cmd.Environ(), "BUILDX_BUILDER="+current)
	}
	if _, err := output(cmd); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		lines := strings.Split(err.Error(), "\n")
		return "", fmt.Errorf("cannot build the job's image; the build ends with:\n%s", strings.Join(lines[max(len(lines)-tailLines, 0):], "\n"))
	}
	return tag, nil
}
