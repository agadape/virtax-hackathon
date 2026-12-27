python3 - "$@" <<'PY'
import os,pty,sys,time,json,select
t=time.time(); out=[]
pid,fd=pty.fork()
if pid==0: os.execvp("bash",["bash","-c","stty cols 150; ./prove.sh"])
while True:
    try: b=os.read(fd,65536)
    except OSError: break
    if not b: break
    out.append([round(time.time()-t,2),b.decode("utf-8","replace")]); sys.stdout.write(out[-1][1]); sys.stdout.flush()
_,s=os.waitpid(pid,0)
open("record.json","w").write(json.dumps({"exit":os.waitstatus_to_exitcode(s),"events":out}))
PY
