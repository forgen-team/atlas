package policy

import "testing"

func TestOuterConditionAndLookup(t *testing.T) {
	src := `export class MenuService {
  async check(dto) {
    if (dto.type === 1 && dto.parentId) {
      const parent = await this.get(dto.parentId)
      if (parent && parent.type === 1) {
        throw new BusinessException(ErrorEnum.ILLEGAL_OPERATION_DIRECTORY_PARENT)
      }
    }
  }
  async create(username) {
    const exists = await this.userRepository.findOneBy({ username })
    if (!isEmpty(exists))
      throw new BusinessException(ErrorEnum.SYSTEM_USER_EXISTS)
  }
}
`
	fs := scanSrc(t, "src/menu.service.ts", src)
	var within, lookup string
	var record string
	for _, s := range fs.signals {
		if s.Text == "parent && parent.type === 1" {
			within = s.Within
		}
		if s.Text == "!isEmpty(exists)" && len(s.Lookup) > 0 {
			lookup, record = s.Lookup[0], s.Record
		}
	}
	if within != "dto.type === 1 && dto.parentId" {
		t.Errorf("within = %q", within)
	}
	if lookup != "username" || record != "user" {
		t.Errorf("lookup %q record %q", lookup, record)
	}
}
