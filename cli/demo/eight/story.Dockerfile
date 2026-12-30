# A small language model that writes a story to /tmp/out: SmolLM2 with 360 million
# numbers (Apache 2.0), run by llama.cpp (MIT) on a processor.
FROM ghcr.io/ggml-org/llama.cpp:light
ADD https://huggingface.co/HuggingFaceTB/SmolLM2-360M-Instruct-GGUF/resolve/main/smollm2-360m-instruct-q8_0.gguf /model.gguf
COPY story.sh /
ENTRYPOINT []
CMD ["sh", "/story.sh"]
