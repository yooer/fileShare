# 前端端到端测试：编译程序，用临时账号和临时数据启动，再用 Playwright 实际操作页面。
# 环境变量：SHARE_DIR 代码目录（默认 ~/projects/share），PY 装了 playwright 的 python（默认 ~/tools/pwvenv/bin/python）
set -e
SHARE_DIR=${SHARE_DIR:-$HOME/projects/share}
PY=${PY:-$HOME/tools/pwvenv/bin/python}
cd "$SHARE_DIR"
export PATH=/usr/local/go/bin:$PATH
go build -o /tmp/share-e2e-bin .
T=$(mktemp -d /tmp/share-e2e.XXXX)
mkdir -p $T/data/文档 $T/data/相册
python3 - "$T/data" <<'PY'
import struct, zlib, sys, os
def png(w,h,rgb):
    raw=b"".join(b"\x00"+bytes(rgb)*w for _ in range(h))
    c=lambda t,d: struct.pack(">I",len(d))+t+d+struct.pack(">I",zlib.crc32(t+d)&0xffffffff)
    return b"\x89PNG\r\n\x1a\n"+c(b"IHDR",struct.pack(">IIBBBBB",w,h,8,2,0,0,0))+c(b"IDAT",zlib.compress(raw))+c(b"IEND",b"")
d=sys.argv[1]
for n,rgb,w,h in (("red.png",(220,40,40),800,500),("green.png",(40,180,90),500,800),("blue.png",(40,90,220),600,600)):
    open(os.path.join(d,"相册",n),"wb").write(png(w,h,rgb))
open(os.path.join(d,"说明.txt"),"w").write("hello")
open(os.path.join(d,"notes.md"),"w").write("# notes")
open(os.path.join(d,"data.zip"),"wb").write(b"PK\x05\x06"+b"\x00"*18)
open(os.path.join(d,"文档","a.pdf"),"wb").write(b"%PDF-1.4")
PY
printf 'e2e\ne2epass123\ne2epass123\n' | /tmp/share-e2e-bin passwd -auth $T/auth.json >/dev/null
/tmp/share-e2e-bin -addr 127.0.0.1:18090 -root $T/data -auth $T/auth.json -cache $T/cache -shares $T/shares.json > $T/server.log 2>&1 &
SP=$!
sleep 1
rm -rf ~/share-e2e-shots
set +e
"$PY" "$SHARE_DIR/e2e/e2e.py" http://127.0.0.1:18090 e2e e2epass123 ~/share-e2e-shots 2>&1 | grep -vE '^\s+(File|\^|return|result|raise|self\.|task\.|mapper)' 
RC=${PIPESTATUS[0]}
kill $SP
echo "--- 服务端非 2xx/3xx 日志 ---"; grep -E ' (4|5)[0-9][0-9] ' $T/server.log | tail -8
echo "--- 临时链接日志 ---"; grep -E "临时链接|/api/shares|upload" $T/server.log | tail -8
ls ~/share-e2e-shots | wc -l
rm -rf $T /tmp/share-e2e-bin
exit $RC
