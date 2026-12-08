-- File roles (internal/filerole, DESIGN §12.1 "노이즈 빼기"): code | test |
-- generated | config | doc, judged once by path when the file is stored.
-- NULL = not judged yet (filerole.Sync fills it in).
ALTER TABLE files ADD COLUMN role TEXT;
