pub mod settle;

// `fn settle` 和 `mod settle` 名字相同但命名空间不同，可以共存。
// 这里再 glob 导出，账户结构体和它生成的客户端模块才能出现在 crate 根。
pub use settle::*;
