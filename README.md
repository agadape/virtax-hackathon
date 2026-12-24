# forkaudit

Entry for the virtax holiday hackathon. Work in progress.

virtax can copy a running machine in a fraction of a second. The copies then have the same memory, and with it the same state of every random number generator in it: two copies of one Redis make the same password, and two copies of a web application hand out the same login token. forkaudit is a guest service for virtax that finds that state in the memory of the programs and gives each copy its own, before the copy runs. Where it cannot, it says so or does not let the copy run.

## Prove it

On GitHub, without a server of your own: fork this repository, open Actions and allow workflows there, choose `prove` and press "Run workflow". It makes a fresh runner a virtax cluster of one, and shows on real machines what copies have in common with virtax alone and with forkaudit. That takes about 8 minutes, and ends with `PROVEN` or with what was not. To try a program of your own, give its image, and what to run in it to get a random value.

On a computer with Ubuntu 26.04 and KVM that you can throw away afterwards, for it installs virtax and changes the network settings:

```
git clone https://github.com/agadape/virtax-hackathon && cd virtax-hackathon
./prove.sh
```

A program of your own:

```
./prove.sh node:24-alpine \
  --command "exec node -e 'require(\"http\").createServer((q, a) => a.end(crypto.randomUUID())).listen(3000)'" \
  --ask "wget -qO- localhost:3000"
```

If you have a cluster already with forkaudit in it as a guest service (see the end of `setup.sh`), set `VIRTAX_API` and `VIRTAX_API_KEY`, and `prove.sh` uses that one.
