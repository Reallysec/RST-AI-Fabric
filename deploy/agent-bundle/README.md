Docker build context for the agent binaries bundled into the server image
(`/usr/local/share/rst-ai-fabric/agent/`), used for GPU node auto-update.

Official releases fill this directory with signed `rst-ai-fabric-agent-linux-<arch>`
binaries, their `.sig` files and `agents.json`. Only this README is committed; with nothing
else here `docker build` produces an image without bundled agents (nodes are simply not
offered updates, install the agent by hand).
