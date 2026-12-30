write=/app/llama-completion; [ -x $write ] || write=/app/llama-cli
$write -m /model.gguf -c 1024 -n 260 -t 2 --temp 1.0 -no-cnv --no-display-prompt -p '<|im_start|>user
Tell me a short story about a lighthouse keeper who finds a door in the sea.<|im_end|>
<|im_start|>assistant
' >/tmp/out 2>/tmp/errors </dev/null
echo "ended with $?" >>/tmp/errors
touch /tmp/done
sleep 99999
