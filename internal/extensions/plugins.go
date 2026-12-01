package extensions

import "sync"

// BuiltinExtension 描述一个随二进制编译内置的扩展能力包（通常由 plugins/* 在 init() 中注册）
type BuiltinExtension struct {
	Name           string
	SpecYAML       []byte
	GuideMD        []byte
	AdapterFactory func(spec *ExtensionSpec) Adapter
}

var (
	builtinMu  sync.RWMutex
	builtinReg []BuiltinExtension
)

// RegisterBuiltin 注册一个内置扩展；同名后注册者覆盖先注册者
func RegisterBuiltin(ext BuiltinExtension) {
	if len(ext.SpecYAML) == 0 {
		return
	}
	builtinMu.Lock()
	defer builtinMu.Unlock()
	for i := range builtinReg {
		if ext.Name != "" && builtinReg[i].Name == ext.Name {
			builtinReg[i] = ext
			return
		}
	}
	builtinReg = append(builtinReg, ext)
}

// ListBuiltins 返回当前所有已挂载的内置扩展副本
func ListBuiltins() []BuiltinExtension {
	builtinMu.RLock()
	defer builtinMu.RUnlock()
	out := make([]BuiltinExtension, len(builtinReg))
	copy(out, builtinReg)
	return out
}

func unregisterBuiltin(name string) {
	builtinMu.Lock()
	defer builtinMu.Unlock()
	for i := 0; i < len(builtinReg); i++ {
		if builtinReg[i].Name == name {
			builtinReg = append(builtinReg[:i], builtinReg[i+1:]...)
			i--
		}
	}
}
