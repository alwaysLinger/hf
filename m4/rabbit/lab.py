"""Start one private RabbitMQ and epmd, tear down only those two children."""
import contextlib,os,pathlib,secrets,socket,subprocess as sp,tempfile,time
P=pathlib.Path
@contextlib.contextmanager
def broker():
    root=P(os.environ['M4_RABBIT_HOME']).resolve()
    eroot=root/'base/usr/lib/erlang'
    rabbit=next((root/'base/usr/lib/rabbitmq/lib').glob('rabbitmq_server-*'))
    bindir=next(eroot.glob('erts-*/bin'))
    with tempfile.TemporaryDirectory(prefix='hf4mq-') as name:
        run=P(name)
        pw=secrets.token_hex(18)
        for port in [14369,15672,25679]:
            with socket.socket() as sock:
                sock.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
                sock.bind(('127.0.0.1',port))
        erl=run/'erl'
        erl.write_text('#!/bin/sh\nexport EMU=beam PROGNAME=erl\nexec "$BINDIR/erlexec" "$@"\n')
        erl.chmod(0o700)
        env=dict(HOME=name,LANG='C.UTF-8',PATH=f"{run}:{bindir}:/usr/bin:/bin",ROOTDIR=str(eroot),BINDIR=str(bindir),
            ERL_EPMD_ADDRESS='127.0.0.1',ERL_EPMD_PORT='14369',ERL_CRASH_DUMP=str(run/'erl_crash.dump'),
            RABBITMQ_NODENAME='m4@localhost',RABBITMQ_CONF_ENV_FILE=str(run/'empty-env'),
            RABBITMQ_CONFIG_FILE=str(run/'rabbitmq.conf'),RABBITMQ_MNESIA_BASE=str(run/'data'),
            RABBITMQ_LOG_BASE=str(run/'logs'),RABBITMQ_PID_FILE=str(run/'pid'),
            RABBITMQ_ENABLED_PLUGINS_FILE=str(run/'enabled_plugins'),RABBITMQ_PLUGINS_DIR=str(rabbit/'plugins'),
            RABBITMQ_PLUGINS_EXPAND_DIR=str(run/'expanded'),
            RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS='+S 2:2 +A 4 -start_epmd false -kernel inet_dist_use_interface {127,0,0,1}')
        (run/'enabled_plugins').write_text('[].\n')
        (run/'rabbitmq.conf').write_text(f"""listeners.tcp.1 = 127.0.0.1:15672
distribution.listener.port_range.min = 25679
distribution.listener.port_range.max = 25679
default_user = hf4
default_pass = {pw}
log.console = true
log.file = false
""")
        children=[]
        with (run/'log').open('wb') as f:
            def spawn(cmd):
                children.append(sp.Popen(cmd,cwd=name,env=env,stdin=sp.DEVNULL,stdout=f,stderr=sp.STDOUT))
            def boot():
                spawn([rabbit/'sbin/rabbitmq-server'])
                for _ in range(240):
                    if any(p.poll()!=None for p in children):raise RuntimeError("broker exited")
                    try:
                        with socket.create_connection(('127.0.0.1',15672),.25):break
                    except OSError:time.sleep(.2)
                else:raise RuntimeError("broker start timeout")
            def restart():
                process=children[-1]
                process.terminate()
                process.wait(timeout=15)
                children.pop()
                boot()
            try:
                spawn([bindir/'epmd','-address','127.0.0.1','-port','14369'])
                boot()
                yield {**os.environ,'M4_RABBIT_PASSWORD':pw,'GORACE':'atexit_sleep_ms=0'}, restart
            except Exception:
                print((run/'log').read_text(errors='replace')[-1700:].replace(pw,'[redacted]'))
                raise
            finally:
                for proc in reversed(children):
                    if proc.poll()==None:proc.terminate()
                    try:proc.wait(12)
                    except sp.TimeoutExpired:proc.kill();proc.wait()

if __name__=='__main__':
    import sys
    if len(sys.argv)<2:raise SystemExit('usage: python3 lab.py COMMAND ARGS...')
    with broker() as (env,_):
        sys.exit(sp.run(sys.argv[1:], env=env).returncode)
