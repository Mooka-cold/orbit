package enterprise

type Repository interface {
	ListTenants() ([]*Tenant, error)
	CreateTenant(CreateTenantRequest) (*Tenant, error)
	Tenant(string) (*Tenant, error)
	CreateSession(string, CreateSessionRequest, string) (*Session, error)
	ListSessions(string) ([]*Session, error)
	Session(string, string) (*Session, error)
	UpdateSession(string, string, func(*Session) error) (*Session, error)
	AppendEvent(string, string, SessionEvent) error
}
