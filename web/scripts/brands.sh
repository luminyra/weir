#!/bin/sh
# Copies the vendors' marks the console shows beside providers and models
# from LobeHub's icon set (MIT, https://github.com/lobehub/lobe-icons) into
# src/assets/brands. The colored mark is taken where there is one; the
# others are one color (currentColor) and are inverted in the dark scheme.
# Run from web/.
set -eu
version=1.107.0
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd "$tmp" && npm pack --silent "@lobehub/icons-static-svg@$version" >/dev/null && tar xzf ./*.tgz)
out=src/assets/brands
rm -rf "$out"
mkdir -p "$out"
for name in anthropic claude openai codex gemini gemma deepseek moonshot kimi zhipu bailian qwen volcengine doubao \
  minimax tencentcloud hunyuan baiducloud wenxin spark siliconcloud openrouter xai grok mistral groq ollama voyage \
  jina cohere vertexai bedrock azure meta stepfun yi baichuan nvidia; do
  src="$tmp/package/icons/$name-color.svg"
  [ -f "$src" ] || src="$tmp/package/icons/$name.svg"
  # The inline style and the 1em size only matter inline; an <img> sizes it.
  sed -e 's/ style="flex:none;line-height:1"//' -e 's/ height="1em"//' -e 's/ width="1em"//' "$src" >"$out/$name.svg"
done
