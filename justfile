# List available commands.
default:
    @just --list

# Build ./bin/belay.
build:
    go build -o bin/belay ./cmd/belay

# Build and install belay onto PATH (GOPATH/bin).
install: build
    go install ./cmd/belay

# Run the test suite.
test:
    go test ./...

skills_dir := env_var_or_default("SKILLS_DIR", home_directory() + "/.agents/skills")

# Link the skills in skills/ into SKILLS_DIR (default ~/.agents/skills).
skills:
    mkdir -p "{{skills_dir}}"
    for skill in skills/*/; do \
      name=$(basename "$skill"); \
      link="{{skills_dir}}/$name"; \
      if [ -e "$link" ] && [ ! -L "$link" ]; then \
        echo "refusing to replace $link: not a symlink" >&2; exit 1; \
      fi; \
      ln -sfn "$(pwd)/${skill%/}" "$link"; \
      echo "linked $link"; \
    done

# Format check, vet, and race tests (what CI runs).
check:
    test -z "$(gofmt -l .)" || (gofmt -l . && false)
    go vet ./...
    go test -race ./...
