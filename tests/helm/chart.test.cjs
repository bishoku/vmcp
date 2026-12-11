// Semantic chart regression tests; no cluster or chart-testing plugin required.
const {test}=require('node:test');const assert=require('node:assert/strict');
const fs=require('node:fs'),os=require('node:os'),path=require('node:path'),cp=require('node:child_process');
const yaml=require('../../web/node_modules/yaml');
const helm=process.env.HELM_BIN||'helm',chart='deploy/helm/vmcp',production=chart+'/examples/production.yaml';
function render(values={},args=[],success=true){
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'vmcp-chart-'));
 try{
  const file=path.join(dir,'values.yaml');fs.writeFileSync(file,yaml.stringify(values));
  const r=cp.spawnSync(helm,['template','test',chart,'-f',production,'-f',file,...args],{encoding:'utf8'});
  if(!success){assert.notEqual(r.status,0,'invalid configuration rendered successfully');return r.stderr;}
  assert.equal(r.status,0,r.stderr);return yaml.parseAllDocuments(r.stdout).map(d=>d.toJSON()).filter(Boolean);
 }finally{fs.rmSync(dir,{recursive:true,force:true});}
}
const deployments=docs=>docs.filter(d=>d.kind==='Deployment');
const env=d=>d.spec.template.spec.containers[0].env;
test('external deployment includes three hardened workloads and an install migration Job',()=>{
 const docs=render(),ds=deployments(docs);assert.equal(ds.length,3);
 const job=docs.find(d=>d.kind==='Job');assert.ok(job);assert.equal(job.metadata.annotations?.['helm.sh/hook'],undefined);
 assert.equal(job.spec.template.spec.automountServiceAccountToken,false);
 for(const d of ds){const p=d.spec.template.spec;assert.equal(p.automountServiceAccountToken,false);assert.equal(p.securityContext.seccompProfile.type,'RuntimeDefault');assert.equal(p.containers[0].securityContext.readOnlyRootFilesystem,true);assert.equal(d.spec.replicas,2);assert.equal(d.spec.strategy.rollingUpdate.maxUnavailable,0);
  const names=env(d).map(e=>e.name);assert.equal(new Set(names).size,names.length,'duplicate environment keys');}
 const dp=ds.find(d=>d.metadata.name.endsWith('data-plane'));
 assert.ok(!env(dp).some(e=>e.name==='VMCP_ADMIN_TOKEN'));assert.ok(env(dp).find(e=>e.name==='VMCP_NODE_ID').valueFrom.fieldRef);
 assert.equal(docs.filter(d=>d.kind==='Secret').length,0,'external secrets must not be copied');
 const ingress=docs.find(d=>d.kind==='Ingress');assert.ok(ingress.spec.rules.flatMap(r=>r.http.paths).every(p=>p.path!=='/metrics'));
});
test('upgrade blocks on a migration hook and manual migration mode emits no Job',()=>{
 const job=render({},['--is-upgrade']).find(d=>d.kind==='Job');assert.equal(job.metadata.annotations['helm.sh/hook'],'pre-upgrade');
 assert.ok(!render({migration:{mode:'manual'}}).some(d=>d.kind==='Job'));
});
test('chart-created secrets are stable and never fall back to random generation',()=>{
 const values={credentials:{masterKey:{existingSecret:'',value:Buffer.alloc(32,1).toString('base64')}},database:{listener:{existingSecret:'',value:'postgres://listener.example/db'}}};
 const a=render(values).filter(d=>d.kind==='Secret'),b=render(values).filter(d=>d.kind==='Secret');assert.deepEqual(a,b);assert.equal(a.length,2);
 assert.ok(a.some(s=>Object.values(s.stringData).includes(values.credentials.masterKey.value)));
});
test('all exporter binaries are independent and use only their own credentials',()=>{
 const docs=render({},['-f',chart+'/examples/exporters.yaml']);assert.equal(deployments(docs).length,6);
 for(const suffix of ['http','kafka','rabbitmq']){
  const d=deployments(docs).find(d=>d.metadata.name.endsWith('audit-exporter-'+suffix));const c=d.spec.template.spec.containers[0];
  assert.equal(env(d).find(e=>e.name==='VMCP_AUDIT_EXPORT_DATABASE_URL').valueFrom.secretKeyRef.key,suffix+'-url');
  assert.ok(!env(d).some(e=>e.name==='VMCP_MASTER_KEY'));assert.equal(c.readinessProbe,undefined);assert.equal(c.ports,undefined);
 }
});
test('autoscaling owns replica count and preserves minimum availability',()=>{
 const docs=render({dataPlane:{autoscaling:{enabled:true,minReplicas:3,maxReplicas:7}}});
 const dp=deployments(docs).find(d=>d.metadata.name.endsWith('data-plane'));assert.equal(dp.spec.replicas,undefined);
 const hpa=docs.find(d=>d.kind==='HorizontalPodAutoscaler');assert.equal(hpa.spec.maxReplicas,7);assert.equal(hpa.spec.minReplicas,3);
});
test('network policies select application components and do not accidentally select dependency pods',()=>{
 const docs=render();const policies=docs.filter(d=>d.kind==='NetworkPolicy');assert.equal(policies.length,4);
 for(const p of policies)assert.ok(p.spec.podSelector.matchLabels['app.kubernetes.io/component']);
 const web=policies.find(p=>p.metadata.name.endsWith('-web'));assert.equal(web.spec.egress.length,2);
 const cpPolicy=policies.find(p=>p.metadata.name.endsWith('control-plane'));assert.equal(cpPolicy.spec.ingress[0].from[0].podSelector.matchLabels['app.kubernetes.io/component'],'web');
});
test('monitoring requires CRDs and packages the existing dashboards and alert groups',()=>{
 assert.match(render({},['-f',chart+'/examples/monitoring.yaml'],false),/CRD is required/);
 const docs=render({},['-f',chart+'/examples/monitoring.yaml','--api-versions','monitoring.coreos.com/v1/ServiceMonitor','--api-versions','monitoring.coreos.com/v1/PrometheusRule']);
 assert.equal(docs.filter(d=>d.kind==='ServiceMonitor').length,2);assert.ok(docs.find(d=>d.kind==='PrometheusRule').spec.groups.length);
 const dashboards=docs.find(d=>d.kind==='ConfigMap'&&d.metadata.name.endsWith('dashboards'));assert.equal(JSON.parse(dashboards.data['operations.json']).uid,'vmcp-operations');
 const rules=docs.find(d=>d.kind==='PrometheusRule').spec.groups.flatMap(g=>g.rules);
 for(const [alert,metric,severity] of [
  ['VMCPAuditLoss','audit_dropped_total','critical'],
  ['VMCPAuditPayloadOmitted','audit_payloads_omitted_total','warning'],
  ['VMCPAuditAdmissionBlocked','audit_strict_blocked_admissions_total','warning'],
  ['VMCPAuditOutcomeFailure','audit_strict_failed_outcomes_total','critical'],
 ]){
  const rule=rules.find(r=>r.alert===alert);
  assert.equal(rule.labels.severity,severity);
  assert.equal(rule.expr,`increase(vmcp_${metric}[5m]) > 0`);
  assert.ok(dashboards.data['operations.json'].includes('vmcp_'+metric));
 }
 for(const file of ['alerts.yml','dashboard.json','mcp-dashboard.json'])assert.equal(fs.readFileSync(chart+'/files/'+file,'utf8'),fs.readFileSync('deploy/observability/'+file,'utf8'));
});
test('all optional pinned dependencies render together',()=>{
 const docs=render({},['-f',chart+'/examples/bundled.yaml']);
 for(const app of ['postgresql','redis','kafka','rabbitmq'])assert.ok(docs.some(d=>d.kind==='StatefulSet'&&d.metadata.labels?.['app.kubernetes.io/name']===app),app+' StatefulSet absent');
});
test('rejects unsafe or conflicting configuration before installation',()=>{
 for(const values of [
  {controlPlane:{image:'vmcp:latest'}},
  {credentials:{masterKey:{value:'bad'}}},
  {runtime:{pool:{minConnections:30,maxConnections:16}}},
  {dataPlane:{terminationGracePeriodSeconds:90},runtime:{drainTimeout:'120s'}},
  {dataPlane:{env:{VMCP_SKIP_MIGRATIONS:false}}},
  {web:{replicas:1}},
  {dataPlane:{autoscaling:{enabled:true,minReplicas:1}}},
  {dataPlane:{podLabels:{'app.kubernetes.io/component':'other'}}},
  {dataPlane:{env:{VMCP_AUDIT_MODE:'best_effort'}}},
  {imagePolicy:{requireDigest:'false'}},
  {migration:{secretEnv:{VMCP_TENANT_ID:{existingSecret:'x',key:'id'}}}},
  {postgresql:{enabled:true}},
  {exporters:{http:{enabled:true,consumer:'bad name'}}},
  {workloadDefault:{}},
 ])render(values,[],false);
});

test('optional router and additional named Secrets render without HTTP health probes',()=>{
 const docs=render({tenantRouter:{enabled:true,image:'registry.example.com/router@sha256:'+'a'.repeat(64),env:{VMCP_TENANT_DIRECTORY:'[]'}},extraSecrets:[{name:'dependency-auth',data:{password:'test-only'}}]});
 const router=deployments(docs).find(d=>d.metadata.name.endsWith('tenant-router'));
 const c=router.spec.template.spec.containers[0];assert.equal(c.ports[0].containerPort,8443);assert.equal(c.readinessProbe,undefined);
 assert.equal(docs.find(d=>d.kind==='Secret'&&d.metadata.name==='dependency-auth').stringData.password,'test-only');
});

test('Omni is optional, has no database credentials and exposes only its MCP routes',()=>{
 const docs=render({omni:{enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'}},ingress:{enabled:true,webHost:'web.example',gatewayHost:'gateway.example'}});
 const d=deployments(docs).find(d=>d.metadata.name.endsWith('omni-mcp'));assert.ok(d);
 assert.ok(!env(d).some(e=>e.name==='VMCP_DATABASE_URL'||e.name==='VMCP_MASTER_KEY'));
 assert.equal(env(d).find(e=>e.name==='VMCP_OMNI_SECRET').valueFrom.secretKeyRef.name,'omni-secret');
 const ingress=docs.find(d=>d.kind==='Ingress');const paths=ingress.spec.rules.flatMap(r=>r.http.paths);
 assert.ok(paths.some(p=>p.path==='/mcp/v1/omni'&&p.pathType==='Exact'));
 assert.ok(!paths.some(p=>p.path.startsWith('/internal')));
 assert.match(render({omni:{enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'}},dataPlane:{enabled:false}},[],false),/omni requires dataPlane/);
});

test('Anonymous Omni access is opt-in on both DP and Omni',()=>{
 for(const enabled of [false,true]){
  const docs=render({omni:{enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'},...(enabled?{allowAnonymous:true}:{})}});
  for(const component of ['data-plane','omni-mcp']){
   const d=deployments(docs).find(d=>d.metadata.name.endsWith(component));
   assert.equal(env(d).find(e=>e.name==='VMCP_OMNI_ALLOW_ANONYMOUS').value,String(enabled));
  }
 }
});

test('Omni embedding profile passes expected dimensions and model-specific prefixes',()=>{
 const omni={enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'},embeddingDimensions:768,embeddingRevision:'model-v2',embeddingQueryPrefix:'query: ',embeddingDocumentPrefix:'passage: '};
 const d=deployments(render({omni})).find(d=>d.metadata.name.endsWith('omni-mcp'));
 for(const [name,value]of Object.entries({VMCP_OMNI_EMBEDDING_DIMENSIONS:'768',VMCP_OMNI_EMBEDDING_REVISION:'model-v2',VMCP_OMNI_EMBEDDING_QUERY_PREFIX:'query: ',VMCP_OMNI_EMBEDDING_DOCUMENT_PREFIX:'passage: '})){assert.equal(env(d).find(e=>e.name===name).value,value);}
 assert.match(render({omni:{...omni,embeddingDimensions:4097}},[],false),/4,?096/);
});

test('Optional reranker wires its own provider key and validated controls only to Omni',()=>{
 const omni={enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'},rerank:{url:'https://models.example/v1/rerank',model:'model',key:{existingSecret:'rerank-provider',key:'api-key'},timeout:'3s',candidates:40,minScore:0.1,noMatchScore:0.0001,confidenceScore:0.1,failurePolicy:'closed'}};
 const ds=deployments(render({omni})),d=ds.find(d=>d.metadata.name.endsWith('omni-mcp'));
 for(const [name,value]of Object.entries({VMCP_OMNI_RERANK_URL:'https://models.example/v1/rerank',VMCP_OMNI_RERANK_TIMEOUT:'3s',VMCP_OMNI_RERANK_CANDIDATES:'40',VMCP_OMNI_RERANK_MIN_SCORE:'0.1',VMCP_OMNI_RERANK_NO_MATCH_SCORE:'0.0001',VMCP_OMNI_RERANK_CONFIDENCE_SCORE:'0.1',VMCP_OMNI_RERANK_FAILURE_POLICY:'closed'})){assert.equal(env(d).find(e=>e.name===name).value,value);}
 assert.deepEqual(env(d).find(e=>e.name==='VMCP_OMNI_RERANK_KEY').valueFrom.secretKeyRef,{name:'rerank-provider',key:'api-key'});
 assert.ok(ds.filter(x=>x!==d).every(x=>!env(x).some(e=>e.name==='VMCP_OMNI_RERANK_KEY')));
 for(const invalid of [{candidates:101},{minScore:1.1},{noMatchScore:-1},{confidenceScore:2},{failurePolicy:'ignore'}]){assert.match(render({omni:{...omni,rerank:{...omni.rerank,...invalid}}},[],false),/rerank/);}
 assert.match(render({omni:{...omni,rerank:{...omni.rerank,model:''}}},[],false),/rerank.model is required/);
 const keyless=deployments(render({omni:{...omni,rerank:{...omni.rerank,key:{existingSecret:'',value:''}}}})).find(d=>d.metadata.name.endsWith('omni-mcp'));
 assert.ok(!env(keyless).some(e=>e.name==='VMCP_OMNI_RERANK_KEY'));
});

test('Omni model egress grants are independent of CP/DP grants',()=>{
 const omni={enabled:true,image:'example/omni@sha256:'+'a'.repeat(64),secret:{existingSecret:'omni-secret'}};
 const runtime={egressAllowCIDRs:['192.168.10.0/24'],egressAllowHosts:['upstream.example']};
 const grant={egressAllowCIDRs:['10.152.183.135/32','10.152.183.136/32'],egressAllowHosts:['embedding.internal','rerank.internal']};
 const keys=['VMCP_EGRESS_ALLOW_CIDRS','VMCP_EGRESS_ALLOW_HOSTS'];
 for(const configured of [false,true]){
  const ds=deployments(render({runtime,omni:{...omni,...(configured?grant:{})}}));
  for(const suffix of ['control-plane','data-plane','omni-mcp']){
   const d=ds.find(d=>d.metadata.name.endsWith(suffix));
   const expected=suffix==='omni-mcp'?(configured?grant:{egressAllowCIDRs:[],egressAllowHosts:[]}):runtime;
   for(const [i,field] of ['egressAllowCIDRs','egressAllowHosts'].entries()){
    const entries=env(d).filter(e=>e.name===keys[i]);
    assert.equal(entries.length,1);assert.equal(entries[0].value,expected[field].join(','));
   }
  }
 }
 const ds=deployments(render({omni:{...omni,...grant}}));
 for(const d of ds.filter(d=>/-(control-plane|data-plane)$/.test(d.metadata.name))){
  for(const key of keys)assert.equal(env(d).find(e=>e.name===key).value,'');
 }
 for(const field of ['egressAllowCIDRs','egressAllowHosts']){
  for(const invalid of ['not-an-array',[42]]){
   assert.match(render({omni:{...omni,[field]:invalid}},[],false),new RegExp(field));
  }
 }
 for(const source of ['env','secretEnv']){
  const value=source==='env'?'10.0.0.0/8':{existingSecret:'bypass',key:'value'};
  assert.match(render({omni:{...omni,[source]:{VMCP_EGRESS_ALLOW_CIDRS:value}}},[],false),/chart-managed/);
 }
});

test('both planes inherit relax and accept an explicit strict override',()=>{
 for(const mode of ['relax','strict']){
  const docs=render(mode==='strict'?{runtime:{auditMode:mode}}:{});
  const modes=deployments(docs).flatMap(d=>env(d).filter(e=>e.name==='VMCP_AUDIT_MODE').map(e=>e.value));
  assert.deepEqual(modes,[mode,mode]);
 }
});

test('composite budgets are opt-in, gateway-only and unambiguous',()=>{
 const budget='VMCP_COMPOSITE_MEMORY_MIB',idle='VMCP_COMPOSITE_MIN_IDLE';
 const settings=docs=>deployments(docs).flatMap(d=>env(d).filter(e=>[budget,idle].includes(e.name)).map(e=>{
  assert.ok(d.metadata.name.endsWith('data-plane'));
  return [e.name,e.value];
 }));
 assert.deepEqual(settings(render()),[[budget,'0'],[idle,'0']]);
 assert.deepEqual(settings(render({},['-f',chart+'/examples/composite.yaml'])),[[budget,'256'],[idle,'0']]);
 const runtime={composite:{memoryMiB:512,minIdle:1}};
 assert.deepEqual(settings(render({runtime})),[[budget,'512'],[idle,'1']]);
 const dataPlane={env:{[budget]:'128'}};
 assert.deepEqual(settings(render({dataPlane})),[[budget,'128']]);
 render({runtime,dataPlane},[],false);
 for(const composite of [{minIdle:1},{memoryMiB:-1},{memoryMiB:1.5},{minIdle:-1}])render({runtime:{composite}},[],false);
});

test('optional certificate preparation uses each workload image and preserves operator trust', () => {
  const original = '/etc/ssl/certs:/etc/corporate-ca';
  const managed = '/etc/vmcp/managed-certs';
  const omni = {enabled: true, image: 'example/omni@sha256:' + 'a'.repeat(64), secret: {existingSecret: 'omni-secret'}};
  for (const enabled of [false, true]) {
    const values = {managedCertificates: {enabled}, dataPlane: {env: {SSL_CERT_DIR: original}}, omni};
    const docs = render(values, ['-f', chart + '/examples/exporters.yaml']);
    for (const deployment of deployments(docs)) {
      const pod = deployment.spec.template.spec;
      const main = pod.containers[0];
      const init = pod.initContainers?.find(c => c.name === 'prepare-certs');
      const applies = enabled && ['control-plane', 'data-plane', 'omni-mcp'].includes(main.name);
      assert.equal(Boolean(init), applies, main.name);
      assert.equal(Boolean(pod.volumes?.some(v => v.name === 'managed-certificates')), applies);
      const roots = main.env?.find(e => e.name === 'SSL_CERT_DIR')?.value;
      const base = main.name === 'data-plane' ? original : '/etc/ssl/certs';
      assert.equal(roots, applies ? base + ':' + managed : main.name === 'data-plane' ? original : undefined);
      if (!applies) continue;
      assert.equal(init.image, main.image);
      assert.deepEqual(init.command, ['/prepare-certs']);
      assert.deepEqual(init.env.find(e => e.name === 'VMCP_DATABASE_URL').valueFrom.secretKeyRef,
        {name: 'vmcp-database', key: 'control-plane-url'});
      assert.equal(main.volumeMounts.find(v => v.mountPath === managed).readOnly, true);
      assert.ok(!init.volumeMounts.find(v => v.mountPath === managed).readOnly);
      if (main.name === 'omni-mcp') assert.ok(!main.env.some(e => e.name === 'VMCP_DATABASE_URL'));
    }
  }
});
