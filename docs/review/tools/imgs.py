from PIL import Image, ImageDraw, ImageFont
import random, sys
out=sys.argv[1]
items=[("weizenfarm",(120,160,70)),("watchtower",(110,100,90)),("woolfarm",(200,120,160)),("ironfarm",(150,150,160)),
("mainbus",(60,110,60)),("smelter",(180,90,40)),("trainstation",(70,90,140)),("arduino",(40,110,150)),
("headphone",(90,90,90)),("planter",(170,140,90)),("lofi",(130,90,170)),("ambient",(40,60,90)),("extra1",(200,180,60)),("extra2",(80,160,160))]
try: font=ImageFont.truetype("/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",64)
except Exception: font=ImageFont.load_default()
for name,c in items:
  for k in range(2):
    random.seed(name+str(k)); W,H=1600,1000
    im=Image.new("RGB",(W,H),c); d=ImageDraw.Draw(im)
    for i in range(40):
      x,y=random.randint(0,W),random.randint(0,H); r=random.randint(20,160)
      cc=tuple(max(0,min(255,v+random.randint(-60,60))) for v in c)
      d.rectangle([x,y,x+r*2,y+r],fill=cc)
    d.text((60,60),f"{name} #{k+1}",fill=(255,255,255),font=font)
    im.save(f"{out}/{name}-{k+1}.jpg",quality=85)
