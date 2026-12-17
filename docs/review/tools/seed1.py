import re, sys, requests
B="http://127.0.0.1:18080"
def login(u,p):
    s=requests.Session()
    t=tok(s.get(B+"/login").text)
    r=s.post(B+"/login",data={"csrf_token":t,"username":u,"password":p},allow_redirects=False)
    assert r.status_code==303,(u,r.status_code,r.text[:300])
    return s
def tok(html): return re.search(r'name="csrf_token" value="([^"]+)"',html).group(1)
def post(s,path,data,expect=303):
    t=tok(s.get(B+"/settings").text if True else "")
    d={"csrf_token":t}; d.update(data)
    r=s.post(B+path,data=d,allow_redirects=False)
    if r.status_code!=expect: print("FAIL",path,r.status_code,re.findall(r'field-error">([^<]+)',r.text)); sys.exit(1)
    return r
a=login("root","rootpassword1")
def catid(name):
    h=a.get(B+"/settings/categories").text
    m=re.search(r'<option value="(\d+)"[^>]*>[^<]*?'+re.escape(name)+r'</option>',h)
    return m.group(1)
def cat(name,parent=None,desc="",slug=""):
    post(a,"/settings/categories",{"name":name,"parent":catid(parent) if parent else "","slug":slug,"description":desc,"visibility":"inherit","upload_limit":"","upload_types":""})
cat("Games",desc="Saves, blueprints and mods for games")
cat("Minecraft","Games")
cat("Schematics","Minecraft")
cat("Factorio","Games")
cat("Blueprints","Factorio")
cat("3D-Druck",slug="3d-druck",desc="Printable models")
cat("Medien",slug="medien")
cat("Musik","Medien",slug="musik")
def field(c,label,typ,options="",unit="",req=False):
    d={"label":label,"type":typ,"options":options,"unit":unit}
    if req: d["required"]="1"
    post(a,"/settings/categories/%s/fields"%catid(c),d)
field("Minecraft","Minecraft version","select","26.3\n26.1\n1.21",req=True)
field("Schematics","Build size","select","Small\nMedium\nLarge")
field("Schematics","Kind","multiselect","Farm\nRedstone\nHouse\nDecoration")
field("Factorio","Game version","text")
field("Blueprints","Throughput","number",unit="/s")
field("Blueprints","Space Age required","bool")
field("3D-Druck","Material","select","PLA\nPETG\nTPU")
field("3D-Druck","Size","dimensions",unit="mm")
field("Musik","Length","number",unit="min")
for u,role in [("mona","moderator"),("ulli","uploader"),("olga","uploader"),("vera","viewer")]:
    post(a,"/settings/users",{"username":u,"email":"","password":u+"password1","role":role})
print("ok")
