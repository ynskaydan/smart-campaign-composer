package segment

// All matches every user. With the consent and dedupe rules of the audience function
// it gives the consented total of a channel (D-03). It holds no value. Only this function
// and Compile create a Fragment (CLAUDE.md, module rules).
func All() Fragment { return Fragment{SQL: "TRUE"} }
