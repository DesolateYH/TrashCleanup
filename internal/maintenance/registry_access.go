package maintenance

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// WindowsRegistry implements RegistryAccess on top of the Windows registry.
// It honors the requested 32-bit or 64-bit registry view and treats missing
// keys as empty when enumerating, while GetString/GetBinary still report
// registry.ErrNotExist for missing values.
type WindowsRegistry struct{}

var _ RegistryAccess = WindowsRegistry{}

// NewWindowsRegistry returns a RegistryAccess backed by the Windows registry.
func NewWindowsRegistry() RegistryAccess {
	return WindowsRegistry{}
}

// viewFlag converts a module-facing view (0, 32, 64) into the corresponding
// KEY_WOW64 flag accepted by the Windows registry API. View 0 leaves the
// process default view unchanged.
func viewFlag(view uint32) (uint32, error) {
	switch view {
	case 0:
		return 0, nil
	case 32:
		return registry.WOW64_32KEY, nil
	case 64:
		return registry.WOW64_64KEY, nil
	default:
		return 0, fmt.Errorf("maintenance: 不支持的注册表视图 %d（必须是 0、32 或 64）", view)
	}
}

func hiveKey(hive Hive) (registry.Key, error) {
	switch hive {
	case HiveCurrentUser:
		return registry.CURRENT_USER, nil
	case HiveLocalMachine:
		return registry.LOCAL_MACHINE, nil
	default:
		return 0, fmt.Errorf("maintenance: 不支持的注册表根 %q", hive)
	}
}

func openRegistryKey(hive Hive, view uint32, path string, access uint32) (registry.Key, error) {
	root, err := hiveKey(hive)
	if err != nil {
		return 0, err
	}
	flag, err := viewFlag(view)
	if err != nil {
		return 0, err
	}
	return registry.OpenKey(root, path, access|flag)
}

func createRegistryKey(hive Hive, view uint32, path string, access uint32) (registry.Key, error) {
	root, err := hiveKey(hive)
	if err != nil {
		return 0, err
	}
	flag, err := viewFlag(view)
	if err != nil {
		return 0, err
	}
	key, _, err := registry.CreateKey(root, path, access|flag)
	return key, err
}

// CreateKey creates path when it does not already exist.
func (WindowsRegistry) CreateKey(hive Hive, view uint32, path string) error {
	key, err := createRegistryKey(hive, view, path, registry.CREATE_SUB_KEY)
	if err != nil {
		return err
	}
	return key.Close()
}

// GetString reads a REG_SZ or REG_EXPAND_SZ value.
func (WindowsRegistry) GetString(hive Hive, view uint32, path, name string) (string, error) {
	key, err := openRegistryKey(hive, view, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	return value, err
}

// SetString writes a REG_SZ value, creating the key when needed.
func (WindowsRegistry) SetString(hive Hive, view uint32, path, name, value string) error {
	key, err := createRegistryKey(hive, view, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(name, value)
}

// GetBinary reads a REG_BINARY value.
func (WindowsRegistry) GetBinary(hive Hive, view uint32, path, name string) ([]byte, error) {
	key, err := openRegistryKey(hive, view, path, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	value, _, err := key.GetBinaryValue(name)
	return value, err
}

// SetBinary writes a REG_BINARY value, creating the key when needed.
func (WindowsRegistry) SetBinary(hive Hive, view uint32, path, name string, value []byte) error {
	key, err := createRegistryKey(hive, view, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetBinaryValue(name, value)
}

// SetRegValue writes value with its exact registry type. Modules that need to
// preserve REG_EXPAND_SZ, REG_MULTI_SZ, REG_DWORD, REG_QWORD, or REG_BINARY use
// this optional extension when the adapter supports it.
func (WindowsRegistry) SetRegValue(hive Hive, view uint32, path string, value RegValue) error {
	key, err := createRegistryKey(hive, view, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	switch value.Type {
	case registry.SZ:
		return key.SetStringValue(value.Name, value.String)
	case registry.EXPAND_SZ:
		return key.SetExpandStringValue(value.Name, value.String)
	case registry.MULTI_SZ:
		return key.SetStringsValue(value.Name, value.MultiString)
	case registry.DWORD:
		return key.SetDWordValue(value.Name, value.DWORD)
	case registry.QWORD:
		return key.SetQWordValue(value.Name, value.QWORD)
	case registry.BINARY:
		return key.SetBinaryValue(value.Name, value.Binary)
	default:
		return fmt.Errorf("maintenance: 不支持的注册表值类型 %d", value.Type)
	}
}

// DeleteValue removes a value. Deleting an absent value is a no-op.
func (WindowsRegistry) DeleteValue(hive Hive, view uint32, path, name string) error {
	key, err := openRegistryKey(hive, view, path, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	defer key.Close()
	if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// DeleteKey removes a key and every key below it. Deleting an absent key is a
// no-op. The x/sys registry package does not expose a view-aware recursive
// delete, so children are removed first with a view-aware leaf delete.
func (WindowsRegistry) DeleteKey(hive Hive, view uint32, path string) error {
	if strings.Trim(path, `\`) == "" {
		return errors.New("maintenance: 拒绝删除注册表根键")
	}
	children, err := WindowsRegistry{}.SubKeys(hive, view, path)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := (WindowsRegistry{}).DeleteKey(hive, view, path+`\`+child); err != nil {
			return err
		}
	}

	root, err := hiveKey(hive)
	if err != nil {
		return err
	}
	flag, err := viewFlag(view)
	if err != nil {
		return err
	}
	if flag == 0 {
		err = registry.DeleteKey(root, path)
	} else {
		err = deleteRegistryKeyEx(root, path, flag)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// SubKeys returns the immediate child key names of path. A missing key is
// treated as empty.
func (WindowsRegistry) SubKeys(hive Hive, view uint32, path string) ([]string, error) {
	key, err := openRegistryKey(hive, view, path, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

// Values returns every value under path. A missing key is treated as empty.
func (WindowsRegistry) Values(hive Hive, view uint32, path string) ([]RegValue, error) {
	key, err := openRegistryKey(hive, view, path, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer key.Close()

	names, err := key.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	values := make([]RegValue, 0, len(names))
	for _, name := range names {
		value, err := readRegistryValue(key, name)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func readRegistryValue(key registry.Key, name string) (RegValue, error) {
	size, valueType, err := key.GetValue(name, nil)
	if err != nil {
		return RegValue{}, err
	}
	buf := make([]byte, size)
	if size > 0 {
		if _, valueType, err = key.GetValue(name, buf); err != nil {
			return RegValue{}, err
		}
	}

	value := RegValue{Name: name, Type: valueType}
	switch valueType {
	case registry.SZ, registry.EXPAND_SZ:
		value.String = decodeUTF16(buf)
	case registry.MULTI_SZ:
		value.MultiString = decodeMultiString(buf)
	case registry.DWORD:
		if len(buf) >= 4 {
			value.DWORD = binary.LittleEndian.Uint32(buf[:4])
		}
	case registry.QWORD:
		if len(buf) >= 8 {
			value.QWORD = binary.LittleEndian.Uint64(buf[:8])
		}
	case registry.BINARY:
		value.Binary = append([]byte{}, buf...)
	default:
		value.Binary = append([]byte{}, buf...)
	}
	return value, nil
}

func decodeUTF16(data []byte) string {
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(data[i:i+2]))
	}
	for len(units) > 0 && units[len(units)-1] == 0 {
		units = units[:len(units)-1]
	}
	return string(utf16.Decode(units))
}

func decodeMultiString(data []byte) []string {
	decoded := decodeUTF16(data)
	if decoded == "" {
		return nil
	}
	parts := strings.Split(decoded, "\x00")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

var procRegDeleteKeyExW = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegDeleteKeyExW")

func deleteRegistryKeyEx(root registry.Key, path string, view uint32) error {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	result, _, _ := procRegDeleteKeyExW.Call(uintptr(root), uintptr(unsafe.Pointer(pathPtr)), uintptr(view), 0)
	if result != 0 {
		return syscall.Errno(result)
	}
	return nil
}
