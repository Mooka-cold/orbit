package auth

type Repository interface {
	NeedsSetup() (bool, error)
	Setup(string, string, string, string) (*PublicUser, error)
	CreateUser(string, string, string, string, Role) (*PublicUser, error)
	Login(string, string) (string, *Session, error)
	Authenticate(string) (*Session, error)
	Logout(string)
	ListUsers(string, bool) ([]PublicUser, error)
}
