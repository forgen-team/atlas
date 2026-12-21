package extract_test

import "testing"

// TestReturnTypedReceiver: a local holding what a function returns, the
// function's return type written as a class (`function getSvc(): Svc`, also
// `async …: Promise<Svc>`), calls that class's method: the service locator
// and factory way of getting a service (`const svc = getSvc(); svc.run()`).
func TestReturnTypedReceiver(t *testing.T) {
	db := extractFiles(t, map[string]string{
		"package.json": `{"name":"api"}`,
		"src/svc.ts": `export class InboundService {
  ingest(x: string) { return x; }
}
`,
		"src/registry.ts": `import { InboundService } from './svc';
let one: InboundService | undefined;
export function getInboundService(): InboundService {
  if (!one) one = new InboundService();
  return one;
}
export const loadInbound = async (): Promise<InboundService> => new InboundService();
`,
		"src/route.ts": `import { getInboundService, loadInbound } from './registry';
export function routes() {
  const svc = getInboundService();
  svc.ingest('a');
}
export async function later() {
  const s = await loadInbound();
  s.ingest('b');
}
`,
	})
	edges := `SELECT COALESCE(fs.symbol_path,'-') || ' -> ' || COALESCE(ts.symbol_path,'-')
		FROM edges e LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol
		WHERE e.kind = 'call_resolved'`
	contains(t, "edges", query(t, db, edges),
		"src/route.ts#routes -> src/svc.ts#InboundService.ingest",
		"src/route.ts#later -> src/svc.ts#InboundService.ingest",
	)
}

// TestInheritedMethodCall: a method the receiver's class does not define
// itself (`this.repo.save()` on a TypeORM-style `class TagRepo extends
// Repository<Tag>`) runs inherited code the class configures in its
// constructor (the entity it handles): the call reaches the constructor.
func TestInheritedMethodCall(t *testing.T) {
	db := extractFiles(t, map[string]string{
		"package.json": `{"name":"api"}`,
		"src/base.ts":  "export class BaseRepository<T> { constructor(e: unknown) {} }\n",
		"src/tag.repository.ts": `import { BaseRepository } from './base';
export class TagRepository extends BaseRepository<string> {
  constructor() { super('tag'); }
  findMany() { return []; }
}
`,
		"src/tag.service.ts": `import { TagRepository } from './tag.repository';
export class TagService {
  constructor(private tagRepository: TagRepository) {}
  save(t: string) { return this.tagRepository.save(t); }
  list() { return this.tagRepository.findMany(); }
}
`,
	})
	edges := `SELECT COALESCE(fs.symbol_path,'-') || ' -> ' || COALESCE(ts.symbol_path,'-')
		FROM edges e LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol
		WHERE e.kind = 'call_resolved'`
	contains(t, "edges", query(t, db, edges),
		"src/tag.service.ts#TagService.save -> src/tag.repository.ts#TagRepository.constructor",
		"src/tag.service.ts#TagService.list -> src/tag.repository.ts#TagRepository.findMany",
	)
}
