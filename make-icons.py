from pathlib import Path
import math, struct, zlib

def png(path,n):
 def chunk(tag, b): return struct.pack('!I',len(b))+tag+b+struct.pack('!I',zlib.crc32(tag+b)&0xffffffff)
 def color(x,y):
  a,b=max(abs(x-.5)-.30,0),max(abs(y-.5)-.30,0)
  if math.hypot(a,b)>.15:return (0,0,0,0)
  if .24 < x < .55 and abs(abs(y-.50)-(.54-x)*.74)<.026 and .29<y<.71:return (115,232,188,255)
  if .56<x<.77 and .63<y<.69:return (115,232,188,255)
  return (int(24+15*y),int(38+21*y),int(45+16*y),255)
 rows=b''.join(b'\0'+bytes(v for x in range(n) for v in color((x+.5)/n,(y+.5)/n)) for y in range(n))
 path.write_bytes(b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('!2I5B',n,n,8,6,0,0,0))+chunk(b'IDAT',zlib.compress(rows,9))+chunk(b'IEND',b''))
root=Path(__file__).parent
for file,n in [('ICON.PNG',64),('ICON_256.PNG',256),('app/ui/images/icon_64.png',64),('app/ui/images/icon_256.png',256)]:png(root/file,n)
