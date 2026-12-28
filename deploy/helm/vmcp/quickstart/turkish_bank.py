"""Synthetic Turkish banking snapshot for the optional Omni playground."""
import re

import demo_upstreams as rest

# Names, locations, rates and amounts are illustrative demo values.
CUSTOMERS = [
    ('Ece Yıldırım', 'Maaşlı', 'Kadıköy', 'İstanbul', 'Yazılım uzmanı'),
    ('Mert Öztürk', 'Öğrenci', 'Çankaya', 'Ankara', 'Üniversite öğrencisi'),
    ('Şükran Çelik', 'Emekli', 'Karşıyaka', 'İzmir', 'Emekli öğretmen'),
    ('İlker Aydın', 'Özel bankacılık', 'Beşiktaş', 'İstanbul', 'Hekim'),
    ('Gökçe Şahin', 'Serbest meslek', 'Nilüfer', 'Bursa', 'Mimar'),
    ('Çağrı Demir', 'Esnaf', 'Muratpaşa', 'Antalya', 'Fırın işletmecisi'),
    ('Zeynep Aksoy', 'Tarım', 'Selçuklu', 'Konya', 'Çiftçi'),
    ('Burak Uçar', 'Maaşlı', 'Tepebaşı', 'Eskişehir', 'Teknisyen'),
    ('Derya Koç', 'Bireysel', 'Ortahisar', 'Trabzon', 'Eczacı'),
    ('Hakan Güneş', 'Emekli', 'Atakum', 'Samsun', 'Emekli mühendis'),
    ('Aslı Ergin', 'Öğrenci', 'Bornova', 'İzmir', 'Yüksek lisans öğrencisi'),
    ('Ömer Taş', 'Maaşlı', 'Seyhan', 'Adana', 'Öğretmen'),
    ('Büşra Arslan', 'Özel bankacılık', 'Üsküdar', 'İstanbul', 'Girişimci'),
    ('Deniz Karaca', 'Serbest meslek', 'Yenimahalle', 'Ankara', 'Avukat'),
    ('Fırat Yalçın', 'Esnaf', 'Şahinbey', 'Gaziantep', 'Bakırcı'),
    ('Mor Kıyı Teknoloji Ltd. Şti.', 'KOBİ', 'Konak', 'İzmir', 'Yazılım'),
    ('Kuzey Filiz Gıda Ltd. Şti.', 'KOBİ', 'İlkadım', 'Samsun', 'Gıda'),
    ('Ova Pusula Makine A.Ş.', 'Ticari', 'Osmangazi', 'Bursa', 'Makine ihracatı'),
    ('Mavi Yamaç Lojistik A.Ş.', 'Kurumsal', 'Akdeniz', 'Mersin', 'Lojistik'),
    ('Anadolu Işık Enerji A.Ş.', 'Kurumsal', 'Çankaya', 'Ankara', 'Yenilenebilir enerji'),
]


def iban(number):
    # Synthetic bank code, reserve digit and 16-digit account field.
    bban = f'999990{number:016d}'
    return f'TR{98 - int(bban + "292700") % 97:02d}{bban}'


def snapshot():
    profiles, accounts, cards, loans, branches = {}, {}, {}, {}, {}
    for i, (name, segment, district, city, occupation) in enumerate(CUSTOMERS, 1):
        cid = f'CUST-{100100+i}'
        aid = f'ACC-{100100+i}01'
        card = f'CRD-{5000+i}'
        branch = f'BR-{1000+i}'
        business = segment in ('KOBİ', 'Ticari', 'Kurumsal')
        risk = 'HIGH' if i in (8, 18) else 'MEDIUM' if i % 3 == 0 else 'LOW'
        branches[branch] = dict(branchId=branch, name=district + ' Şubesi', city=city,
                                address=f'Banka Caddesi No: {i} {district}/{city}', hours='Hafta içi 09:00–17:00')
        profiles[cid] = dict(customerId=cid, fullName=name, segment=segment, city=city,
                             customerType='CORPORATE' if business else 'INDIVIDUAL',
                             occupation=occupation, status='ACTIVE', riskRating=risk,
                             kycStatus='REVIEW' if risk == 'HIGH' else 'VERIFIED',
                             homeBranchId=branch, email=f'musteri{i}@meridyen.example',
                             mobile=f'+90 5** *** 10 {i:02d}',
                             address=f'Örnek Mahallesi {100+i}. Sokak No: {i} {district}/{city}',
                             accountIds=[aid], cardIds=[card], loanIds=[])
        balance = (250000*i if business else 3500+i*125 if segment == 'Öğrenci' else 32000+i*4100)
        accounts[aid] = dict(accountId=aid, customerId=cid, holderName=name, iban=iban(10010000+i*100+1),
                             branchId=branch, currency='TRY', ledgerBalance=balance, availableBalance=balance-250,
                             holds=250, productCode='TR-TICARI' if business else 'TR-VADESIZ')
        cards[card] = dict(cardId=card, customerId=cid, accountId=aid, network='TROY',
                           maskedPan=f'**** **** **** {7200+i}', status='FROZEN' if i == 8 else 'ACTIVE',
                           cardType='Ticari kredi kartı' if business else 'Banka kartı', currency='TRY',
                           dailyLimit=50000 if business else 5000)
        if i in (1, 5, 6, 7, 8, 12, 16, 18, 19):
            lid = f'LN-{700100+i}'
            profiles[cid]['loanIds'].append(lid)
            loans[lid] = dict(loanId=lid, customerId=cid, accountId=aid, currency='TRY',
                              productCode='TR-ISLETME' if business else 'TR-IHTIYAC',
                              remainingPrincipal=600000 if business else 60000, remainingMonths=6,
                              monthlyRatePercent=3, daysPastDue={8: 35, 18: 12}.get(i, 0))
    return profiles, accounts, cards, loans, branches


PROFILES, ACCOUNTS, CARDS, LOANS, BRANCHES = snapshot()


def schedule(loan):
    principal = loan['remainingPrincipal'] // loan['remainingMonths']
    return [dict(month=i+1, principal=principal, interest=principal*(6-i)*0.03,
                 total=round(principal*(1+(6-i)*0.03), 2)) for i in range(6)]


def operations():
    """Retain the original domain assignments, HTTP methods and resource paths."""
    source = {o['name']: o for u in rest.UPSTREAMS for o in u['operations']}
    result = {}

    # The original field glossary describes UK instruments and identifiers.
    docs = {key: '' for key in rest.FIELD_DOCS}

    def add(name, description, rules, params=(), body=None):
        original = source.get(name, dict(method='GET', path='/cif/v1/customers/ids'))
        result[name] = rest.op(name, original['method'], original['path'], description, rules,
                               params, body, docs=docs)

    def fixed(name, desc, payload):
        add(name, desc, [rest.rule('success', rest.ok(payload))])

    def lookup(name, desc, field, table):
        rules = rest.lookup(field, table, field)
        schema = rest.S(field + ' — örnek ' + next(iter(table)), minLength=1, maxLength=100)
        # WireMock configurations allow 20 rules. Validate unknown IDs at the tool boundary.
        if len(table) == 20:
            rules.pop()
            schema['enum'] = list(table)
        add(name, desc, rules, [rest.q(field, schema)])

    def customer(name, desc, fn):
        lookup(name, desc, 'customerId', {cid: dict(customerId=cid, **fn(c)) for cid, c in PROFILES.items()})

    def grouped(name, desc, key, rows):
        customer(name, desc, lambda c: {key: [r for r in rows if r['customerId'] == c['customerId']]})

    fixed('list_customer_ids', 'Tüm banka müşterilerinin müşteri numaralarını (customerId) listele. List all customer IDs.',
          dict(customerIds=list(PROFILES), total=len(PROFILES)))
    lookup('get_customer_profile', 'Müşterinin kimlik, adres, iletişim ve ürün bilgilerini getir.', 'customerId', PROFILES)
    search = []
    for cid, c in PROFILES.items():
        terms = [cid, c['email'], c['fullName'], *c['fullName'].split()]
        pattern = '(?iu)^(' + '|'.join(re.escape(t) for t in terms if len(t) >= 2 and t not in ('Ltd.', 'Şti.', 'A.Ş.')) + ')$'
        search.append(rest.rule(cid.lower(), rest.ok(dict(total=1, results=[c])), query={'query': rest.rx(pattern)}))

    add('search_customers', 'Ad, soyad, tam unvan, e-posta veya müşteri numarasıyla müşteri ara.',
        search, [rest.q('query', rest.S('Örneğin Ece Yıldırım', minLength=2, maxLength=100))])
    customer('get_customer_contact_preferences', 'İletişim tercihleri ve ticari ileti izinlerini getir.',
             lambda c: dict(preferredLanguage='tr-TR', preferredChannel='SMS', marketingOptIn=c['riskRating'] == 'LOW'))
    grouped('list_customer_accounts', 'Müşterinin mevduat hesaplarını, IBAN ve bakiyelerini listele.', 'accounts', ACCOUNTS.values())
    lookup('get_account_details', 'Hesap sahibini, şube ve IBAN bilgilerini getir.', 'accountId', ACCOUNTS)
    lookup('get_account_balance', 'Kullanılabilir bakiye, hesap bakiyesi ve bloke tutarını öğren.', 'accountId',
           {k: {f: a[f] for f in ('accountId', 'currency', 'ledgerBalance', 'availableBalance', 'holds')} for k, a in ACCOUNTS.items()})
    transactions, statements, scores, payees, payments, orders = {}, {}, {}, [], {}, {}
    for i, (aid, a) in enumerate(ACCOUNTS.items(), 1):
        cid = a['customerId']
        corporate = a['productCode'] == 'TR-TICARI'
        payee = 'Çınar Ofis Ltd. Şti.' if corporate else 'Işıl Kaya'
        dest = iban(70000002 if corporate else 70000001)
        payees.append(dict(customerId=cid, name=payee, iban=dest))
        txs = []
        for j, (description, amount) in enumerate([
                ('Tedarikçi ödemesi' if corporate else 'Kira payı', -2500),
                ('Elektrik faturası', -850), ('Satış tahsilatı' if corporate else 'Gelen EFT', 12000)]):
            tid = f'TXN-{i:02d}-{j}'
            txs.append(dict(transactionId=tid, bookingDate=f'2026-10-{24-j}', description=description,
                            amount=amount, currency='TRY'))
            scores[tid] = dict(transactionId=tid, riskScore=87 if i == 8 and j == 0 else 12+j)
        transactions[aid] = dict(accountId=aid, transactions=txs)
        statements[aid] = dict(accountId=aid, period='2026-10', currency='TRY', closingBalance=a['ledgerBalance'],
                               openingBalance=a['ledgerBalance']-sum(t['amount'] for t in txs), transactions=txs)
        pid = f'PAY-{i:04d}'
        if i in (1, 16):
            payments[pid] = dict(paymentId=pid, sourceAccountId=aid, beneficiaryName=payee, iban=dest,
                                 scheme='HAVALE', status='COMPLETED', amount=2500, currency='TRY', transactionId=txs[0]['transactionId'])
        orders[aid] = dict(accountId=aid, standingOrders=[dict(standingOrderId=f'SO-{i:04d}', frequency='MONTHLY',
                                                               amount=2500, currency='TRY', beneficiaryName=payee)])
    lookup('list_account_transactions', 'Son hesap hareketlerini listele.', 'accountId', transactions)
    lookup('get_account_statement', 'Ekim 2026 hesap ekstresini getir.', 'accountId', statements)
    grouped('list_saved_payees', 'Kayıtlı alıcıları ve IBAN bilgilerini listele.', 'payees', payees)

    def status_lookup(name, desc, field, table, pattern, status):
        rules = rest.lookup(field, table, field)
        rules[-1] = rest.trule('simulated', {field: rest.qv(field), 'status': status},
                               query={field: rest.rx(pattern)})
        add(name, desc, rules, [rest.q(field, rest.S('İşlem referansı', pattern='^('+'|'.join(table)+'|'+pattern+')$'))])

    status_lookup('get_payment_status', 'Yurt içi transfer durumunu sorgula.', 'paymentId',
                  payments, 'SIM-[0-9]{8}', 'ACCEPTED')
    lookup('list_standing_orders', 'Düzenli ödeme talimatlarını listele.', 'accountId', orders)
    risk_rules = []
    for score in sorted({v['riskScore'] for v in scores.values()}):
        ids = [k for k, v in scores.items() if v['riskScore'] == score]
        risk_rules.append(rest.trule(f'risk-{score}', dict(transactionId=rest.qv('transactionId'), riskScore=score),
                                     query={'transactionId': rest.rx('|'.join(ids))}))
    add('get_transaction_risk_score', 'Hesap hareketinin dolandırıcılık risk puanını sorgula.', risk_rules,
        [rest.q('transactionId', rest.S('Hesap hareketi', enum=list(scores)))])

    grouped('list_customer_cards', 'Banka ve kredi kartlarını listele.', 'cards', CARDS.values())
    lookup('get_card_details', 'Kartın durumunu, ağını ve günlük limitini getir.', 'cardId', CARDS)
    lookup('list_card_transactions', 'Kart harcamalarını ve işyeri bilgilerini listele.', 'cardId',
           {k: dict(cardId=k, transactions=[dict(transactionId='POS-'+k, merchant='Örnek Market', amount=425,
                                                currency='TRY', date='2026-10-15')]) for k in CARDS})
    status_lookup('get_dispute_case', 'Kart harcama itirazını sorgula.', 'disputeId',
           {'DSP-01': dict(disputeId='DSP-01', transactionId='POS-CRD-5008', status='OPEN', reason='İşlem bana ait değil')}, 'DSP-SIM-[0-9]{6}', 'OPEN')
    grouped('list_fraud_alerts', 'Şüpheli işlem uyarılarını listele.', 'alerts',
            [dict(customerId='CUST-100108', alertId='FR-08', transactionId='TXN-08-0', status='OPEN')])
    aml = dict(customerId='CUST-100118', caseId='AML-18', status='REVIEW', reason='Olağan dışı işlem hacmi')
    grouped('list_aml_alerts', 'Kara para aklamayla mücadele (AML) incelemelerini listele.', 'alerts', [aml])
    lookup('get_aml_case', 'MASAK uyum incelemesi için vaka detayını getir.', 'caseId', {'AML-18': aml})
    customer('get_kyc_status', 'Müşteri tanıma (KYC) durumunu ve risk sınıfını getir.',
             lambda c: dict(status=c['kycStatus'], riskRating=c['riskRating']))
    lookup('list_required_kyc_documents', 'Müşteri tipine göre kimlik tespiti için örnek belge listesini getir.', 'customerType',
           {'INDIVIDUAL': dict(documents=['T.C. kimlik kartı', 'Yerleşim yeri belgesi']),
            'CORPORATE': dict(documents=['Vergi levhası', 'Ticaret sicil gazetesi', 'İmza sirküleri', 'Gerçek faydalanıcı beyanı'])})
    customer('get_credit_bureau_report', 'Örnek kredi risk raporu ve ödeme geçmişini getir.',
             lambda c: dict(score={'LOW': 1720, 'MEDIUM': 1250, 'HIGH': 810}[c['riskRating']],
                            missedPayments=int(c['riskRating'] == 'HIGH')))
    customer('get_internal_risk_grade', 'Banka içi kredi risk derecesini getir.',
             lambda c: dict(grade={'LOW': 'A', 'MEDIUM': 'B', 'HIGH': 'C'}[c['riskRating']]))
    grouped('list_customer_loans', 'Müşterinin ihtiyaç ve işletme kredilerini listele.', 'loans', LOANS.values())
    lookup('get_loan_details', 'Kredinin kalan anaparasını ve vadesini getir.', 'loanId', LOANS)
    lookup('get_repayment_schedule', 'Kalan eşit anaparalı kredi taksitlerini listele.', 'loanId',
           {k: dict(loanId=k, currency='TRY', installments=schedule(v)) for k, v in LOANS.items()})
    lookup('get_early_settlement_quote', 'Taksit gününde masrafsız erken kapama tutarını simüle et.', 'loanId',
           {k: dict(loanId=k, currency='TRY', amount=v['remainingPrincipal']) for k, v in LOANS.items()})
    overdue = {v['customerId']: dict(**v, caseId='COL-'+k) for k, v in LOANS.items() if v['daysPastDue']}
    fixed('list_arrears_accounts', 'Gecikmedeki kredileri ve gecikme günlerini listele.', dict(arrears=list(overdue.values())))
    lookup('get_collection_case', 'Müşterinin tahsilat dosyasını getir.', 'customerId', overdue)

    fixed('get_fx_rates', 'Örnek döviz kurlarını TL karşılığıyla getir.', dict(base='TRY', USDTRY=42.50, EURTRY=49.75))
    fixed('get_interest_rate_curve', 'Örnek TL faiz eğrisini getir.', dict(currency='TRY', reference='TLREF',
          tenors=[dict(days=1, annualPercent=39), dict(days=30, annualPercent=38), dict(days=90, annualPercent=37)]))
    fixed('get_liquidity_position', 'Örnek TL likidite pozisyonunu getir.', dict(currency='TRY', available=78000000, reserved=12500000))
    letters = {f'LC-{i}': dict(lcReference=f'LC-{i}', customerId=f'CUST-{100100+i}', amount=i*5000,
                              currency='EUR', beneficiary='Örnek Makine GmbH', status='OPEN') for i in (18, 19)}
    grouped('list_letters_of_credit', 'Müşterinin akreditiflerini listele.', 'letters', letters.values())
    lookup('get_letter_of_credit', 'Akreditif referansıyla dış ticaret detayını getir.', 'lcReference', letters)
    grouped('list_bank_guarantees', 'Banka teminat mektuplarını listele.', 'guarantees',
            [dict(customerId='CUST-100120', reference='TM-20', amount=900000, currency='TRY', type='Kesin teminat')])
    portfolios = {f'PF-{i}': dict(portfolioId=f'PF-{i}', customerId=f'CUST-{100100+i}', currency='TRY',
                                 holdings=[dict(asset='BIST 30 endeks fonu', value=20000*i),
                                           dict(asset='Devlet tahvili', value=30000*i)]) for i in (4, 13, 20)}
    grouped('get_portfolio_summary', 'Yatırım portföylerinin TL değerini getir.', 'portfolios',
            [dict(customerId=p['customerId'], portfolioId=k, currency='TRY', total=sum(h['value'] for h in p['holdings']))
             for k, p in portfolios.items()])
    lookup('list_portfolio_holdings', 'Portföydeki fon ve tahvilleri listele.', 'portfolioId', portfolios)
    customer('get_investor_risk_profile', 'Yatırımcı risk tercihini getir.',
             lambda c: dict(profile='Dengeli' if c['segment'] == 'Özel bankacılık' else 'Belirlenmedi'))
    products = {code: dict(productCode=code, name=label, currency='TRY', **terms) for code, label, terms in [
        ('TR-VADESIZ', 'Vadesiz TL hesabı', dict(minimumBalance=0)),
        ('TR-TICARI', 'Ticari TL hesabı', dict(minimumBalance=0)),
        ('TR-VADELI', 'Vadeli TL mevduat', dict(days=32, annualGrossPercent=38)),
        ('TR-IHTIYAC', 'İhtiyaç kredisi', dict(monthlyRatePercent=3)),
        ('TR-ISLETME', 'İşletme kredisi', dict(monthlyRatePercent=3))]}
    fixed('list_banking_products', 'Mevduat ve kredi ürün kataloğunu listele.', dict(products=list(products.values())))
    lookup('get_product_terms', 'Ürün koduyla örnek ürün koşullarını getir.', 'productCode', products)
    fixed('get_savings_rates', 'Vadeli mevduat için örnek yıllık brüt faiz oranlarını getir.', dict(rates=[products['TR-VADELI']]))
    cities = sorted({b['city'] for b in BRANCHES.values()})
    lookup('find_branches', 'İl bazında şubeleri ve çalışma saatlerini bul.', 'city',
           {city: dict(branches=[b for b in BRANCHES.values() if b['city'] == city]) for city in cities})
    lookup('find_atms', 'İl bazında para yatırma özellikli ATM bul.', 'city',
           {city: dict(atms=[dict(atmId='ATM-'+k, address=b['address'], cashDeposit=True)
                             for k, b in BRANCHES.items() if b['city'] == city]) for city in cities})
    templates = {'EFT': 'Hesabınıza EFT geldi.', 'KART': 'Kartınız kullanıma kapatıldı.'}
    fixed('list_notification_templates', 'Bildirim şablonlarını listele.', dict(templates=templates))
    customer('list_notification_history', 'Gönderilen müşteri bildirimlerini listele.',
             lambda c: dict(messages=[dict(channel='SMS', text=templates['KART' if c['customerId'] == 'CUST-100108' else 'EFT'])]))
    complaint = dict(complaintId='S-08', customerId='CUST-100108', subject='Kart harcama itirazı', status='OPEN', disputeId='DSP-01')
    grouped('list_customer_complaints', 'Müşteri şikayetlerini listele.', 'complaints', [complaint])
    status_lookup('get_complaint', 'Şikayet kaydının durumunu sorgula.', 'complaintId', {'S-08': complaint}, 'S-SIM-[0-9]{6}', 'OPEN')

    def choice(label, values):
        return rest.S(label, enum=list(values))

    money = rest.N('Tutar', minimum=0.01)
    client = choice('Müşteri numarası', PROFILES)
    account = choice('Kaynak hesap', ACCOUNTS)
    card = choice('Kart numarası yerine kart kimliği', CARDS)
    text = rest.S('Açıklama', minLength=2, maxLength=250)
    tr_iban = rest.S('Boşluksuz Türkiye IBAN', pattern='^TR[0-9]{24}$')
    checks = [rest.rule(f'match-{i}', rest.ok(dict(result='MATCH')),
                        query={'iban': rest.eq(p['iban']), 'payeeName': rest.eq(p['name'])})
              for i, p in enumerate([payees[0], payees[-1]])]
    checks.append(rest.rule('mismatch', rest.ok(dict(result='NO_MATCH')), priority=500))
    add('validate_payee_name', 'Kayıtlı alıcının adı ve IBAN eşleşmesini kontrol et.', checks,
        [rest.q('iban', tr_iban), rest.q('payeeName', text)])
    add('cancel_standing_order', 'Düzenli ödeme talimatı iptalini simüle et.',
        [rest.trule('cancel', dict(standingOrderId=rest.qv('standingOrderId'), status='CANCELLED'))],
        [rest.q('standingOrderId', choice('Talimat', [o['standingOrders'][0]['standingOrderId'] for o in orders.values()]))])

    def simulate(name, desc, fields, response):
        add(name, desc + ' (Kalıcı değişiklik yapmayan demo.)', [rest.trule('simulation', response)],
            body=rest.obj(fields, fields))

    simulate('update_customer_contact_details', 'Müşteri iletişim adresini güncelle.',
             dict(customerId=client, address=text), dict(customerId=rest.jb('customerId'), status='PENDING_VERIFICATION'))
    simulate('initiate_domestic_payment', 'TL havale, EFT veya FAST transferi başlat.',
             dict(sourceAccountId=account, beneficiaryName=text, iban=tr_iban, amount=money,
                  scheme=choice('Transfer yöntemi', ['HAVALE', 'EFT', 'FAST']), reference=text),
             dict(paymentId='SIM-'+rest.rnd(8), currency='TRY', scheme=rest.jb('scheme'),
                  amount=rest.Raw(rest.jb('amount')), status='ACCEPTED'))
    fx = {'USD': 42.5, 'EUR': 49.75}
    lookup('get_fx_quote', 'TL ile bir birim döviz alış teklifi al.', 'buyCurrency',
           {k: dict(quoteId='FX-'+k, buyCurrency=k, sellCurrency='TRY', rate=v) for k, v in fx.items()})
    simulate('initiate_international_payment', 'SWIFT yurt dışı döviz transferi başlat.',
             dict(sourceAccountId=account, beneficiaryName=text, beneficiaryIban=text, amount=money,
                  quoteId=choice('Kur teklifi', ['FX-USD', 'FX-EUR'])),
             dict(uetr=rest.UUID, status='ACCEPTED', quoteId=rest.jb('quoteId')))
    add('track_swift_payment', 'SWIFT transferini UETR ile takip et.',
        [rest.trule('track', dict(uetr=rest.qv('uetr'), status='IN_TRANSIT'))],
        [rest.q('uetr', rest.S('SWIFT referansı', pattern='^[a-fA-F0-9-]{36}$'))])
    for action, status, desc in [('freeze', 'FROZEN', 'Kartı geçici olarak kapat.'),
                                 ('unfreeze', 'ACTIVE', 'Kartı tekrar kullanıma aç.')]:
        simulate(action+'_card', desc, dict(cardId=card), dict(cardId=rest.jb('cardId'), status=status))
    simulate('update_card_spending_limits', 'Günlük kart harcama limitini değiştir.',
             dict(cardId=card, dailyLimit=money), dict(dailyLimit=rest.Raw(rest.jb('dailyLimit')), cardId=rest.jb('cardId')))
    simulate('open_card_dispute', 'Kart harcama itirazı aç.', dict(transactionId=choice('İşlem', ['POS-'+k for k in CARDS]), description=text),
             dict(disputeId='DSP-SIM-'+rest.rnd(6), status='OPEN'))
    simulate('resolve_fraud_alert', 'Şüpheli işlem uyarısını sonuçlandır.',
             dict(alertId=choice('Uyarı', ['FR-08']), outcome=choice('Karar', ['FRAUD', 'GENUINE'])),
             dict(alertId=rest.jb('alertId'), status='RESOLVED', outcome=rest.jb('outcome')))
    simulate('screen_party', 'Yaptırım listesi taraması yap.', dict(fullName=text), dict(result='SIMULATED_NO_MATCH'))
    simulate('start_kyc_refresh', 'Kimlik bilgilerini yenileme sürecini başlat.', dict(customerId=client),
             dict(caseId='KYC-'+rest.rnd(6), status='OPEN'))
    credit = choice('Kredi türü', ['TR-IHTIYAC', 'TR-ISLETME'])
    lookup('get_loan_quote', 'Altı aylık örnek kredi teklifini getir.', 'productCode',
           {l['productCode']: dict(amount=l['remainingPrincipal'], termMonths=6, monthlyRatePercent=3,
                                   currency='TRY', installments=schedule(l)) for l in LOANS.values()})
    simulate('submit_loan_application', 'Kredi başvurusu yap.', dict(customerId=client, productCode=credit, amount=money),
             dict(applicationId='APP-'+rest.rnd(6), status='REVIEW'))
    add('get_loan_application', 'Kredi başvurusu durumunu sorgula.',
        [rest.trule('review', dict(applicationId=rest.qv('applicationId'), status='REVIEW'))],
        [rest.q('applicationId', rest.S('Başvuru numarası', pattern='^APP-[0-9]{6}$'))])
    simulate('propose_payment_arrangement', 'Gecikmedeki krediye ödeme planı öner.',
             dict(caseId=choice('Dosya', [v['caseId'] for v in overdue.values()]), monthlyAmount=money),
             dict(caseId=rest.jb('caseId'), status='REVIEW'))
    simulate('book_branch_appointment', 'Şubeden randevu al.',
             dict(customerId=client, branchId=choice('Şube', BRANCHES), preferredDate=rest.S('Tarih', format='date'), topic=text),
             dict(appointmentId='RND-'+rest.rnd(6), status='REQUESTED'))
    simulate('send_customer_notification', 'Müşteriye bildirim gönder.',
             dict(customerId=client, channel=choice('Kanal', ['EMAIL', 'SMS', 'PUSH']), templateId=choice('Şablon', templates)),
             dict(messageId='MSG-'+rest.rnd(6), status='QUEUED'))
    simulate('log_customer_complaint', 'Müşteri şikayeti kaydet.', dict(customerId=client, summary=text),
             dict(complaintId='S-SIM-'+rest.rnd(6), status='OPEN'))
    return result


def configure(projects, upstreams, servers, omni):
    """Use a dedicated project for the aggregate. Leave all scoped servers off Omni."""
    tools = operations()
    selections = []
    for upstream in upstreams:
        names = [op['name'] for op in upstream['rest']['operations']]
        if upstream['slug'] == 'customer-master':
            names.insert(0, 'list_customer_ids')
        upstream['rest']['operations'] = [tools[n] for n in names]
        upstream['description'] = 'Türkiye bankacılık demosu — ' + ' '.join(tools[n]['description'] for n in names)
        selections.extend(dict(upstream=upstream['slug'], tool=n) for n in names)
    for server in servers:
        server['omniEnabled'] = False
        server['description'] = server['description'].replace('Faster Payments, BACS, CHAPS', 'FAST, EFT, havale')
        guidance = server['guidance']['instructions']
        server['guidance']['instructions'] = guidance.replace('SONIA', 'TLREF').replace('SAR ', 'ŞİB ')
    projects.append(dict(slug='meridian-tr', name='Meridian Türkiye', ownerTeam='data-science-ai-lab'))
    servers.append(dict(slug='meridian-tr-omni', name='Meridian Türkiye Bankacılık', project='meridian-tr',
                        description='Türkiye bankacılık demosu. Tüm alanlar ve 20 sentetik müşteri.',
                        enabled=True, authRequired=True, omniEnabled=omni, tools=selections,
                        guidance=dict(instructions='Yalnızca sentetik demo verisi kullan. Müşteri numaralarını list_customer_ids '
                                                   'ile bul. Yazma işlemleri simülasyondur. İşlemden önce kullanıcıdan onay al.')))
