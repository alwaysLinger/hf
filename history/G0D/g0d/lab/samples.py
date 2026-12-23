import copy,json
def make(mode,n):
    def js(x):return json.dumps(x,ensure_ascii=False)
    if mode=='http':
        a=[dict(case='one',method='POST',path='/submit',body='{"x":4}',status=200,content_type='application/json',raw='{"flag":true,"ids":[1,2],"note":null}'),
           dict(case='two',method='GET',path='/ping',body='',status=200,content_type='text/plain',raw='OK')]
        b=copy.deepcopy(a);r,s=a[0],b[0]
        if n=='identical':pass
        elif n=='object_order':s['raw']='{"ids":[1,2],"note":null,"flag":true}'
        elif n=='whitespace':s['raw']=' \n'+s['raw']+' '
        elif n=='plus_json':
            r['content_type']=s['content_type']='application/problem+json; charset=utf-8'
            s['raw']='{"note":null,"ids":[1,2],"flag":true}'
        elif n=='text_format':b[1]['raw']='OK\n'
        elif n=='header_param':s['content_type']+='; charset=utf-8'
        elif n=='status':s['status']=201
        elif n=='bool_number':s['raw']=s['raw'].replace('true','1')
        elif n=='missing_null':s['raw']=s['raw'].replace(',"note":null','')
        elif n=='array_swap':s['raw']=s['raw'].replace('1,2','2,1')
        elif n=='large_integer':r['raw']='9007199254740992';s['raw']='9007199254740993'
        elif n=='numeric_notation':r['raw']='1';s['raw']='1.0'
        elif n=='method':s['method']='PUT'
        elif n=='path':s['path']+='/'
        elif n=='request_body':s['body']='{"x":5}'
        elif n=='order':b.reverse()
        elif n=='case_missing':b.pop()
        elif n=='case_extra':a.pop()
        elif n=='duplicate_case':b.append(copy.deepcopy(s))
        elif n=='malformed_json':s['raw']='{"x":1'
        elif n=='duplicate_key':s['raw']='{"flag":false,"flag":true,"ids":[1,2],"note":null}'
        elif n=='unpaired_surrogate':s['raw']='"\\ud800"'
        elif n=='wrong_status_type':s['status']='200'
        elif n=='unknown_field':s['extra']='x'
        elif n=='empty_source':a=[];b=[]
        else:raise ValueError(n)
    elif mode=='rows':
        a=[dict(tenant='a',id='L',name='é',flag=False),dict(tenant='b',id='L',name=' ',flag=True)]
        b=copy.deepcopy(a)
        if n=='identical':pass
        elif n=='reorder':b.reverse()
        elif n=='delimiter_pair':
            a[0].update(tenant='a:b',id='c');a[1].update(tenant='a',id='b:c')
            b=copy.deepcopy(a[::-1])
        elif n=='changed_tenant':b[0]['tenant']=' a'
        elif n=='swap_values':b[0]['flag'],b[1]['flag']=True,False
        elif n=='missing':b.clear()
        elif n=='extra':b.append(dict(b[0],id='Y'))
        elif n=='blank_vs_empty':b[1]['name']=''
        elif n=='unicode_normalization':b[0]['name']='e\u0301'
        elif n=='duplicate_key':b.append(copy.deepcopy(b[0]))
        elif n=='missing_key':del b[0]['tenant']
        elif n=='numeric_key':b[0]['id']=5
        else:raise ValueError(n)
    else:
        a=[dict(tenant='shop',id='a',done=True),dict(tenant='shop',id='b',done=False)]
        b=[dict(x,done=True,attempts=int(not x['done']),receipts=1)for x in a]
        if n=='normal':pass
        elif n=='retry':b[1]['attempts']=2
        elif n=='old_redelivered':b[0]['attempts']=1
        elif n=='never_attempted':b[1]['attempts']=0
        elif n=='incomplete':b[1]['done']=False
        elif n=='missing_receipt':b[1]['receipts']=0
        elif n=='double_receipt':b[1]['receipts']=2
        elif n=='missing_event':b.pop()
        elif n=='unknown_done':a[1]['done']=None
        elif n=='negative_attempts':b[1]['attempts']=-1
        elif n=='duplicate_row':b.append(copy.deepcopy(b[0]))
        else:raise ValueError(n)
    return a,b
