-- Quem, no servidor de código, acionou a tarefa por último. Com a conta de um
-- time, o MR e os comentários saem como o robô: é este nome que diz a pedido de
-- quem. Vazio nas tarefas antigas e nas que ninguém pediu na hora.
ALTER TABLE tasks ADD COLUMN requested_by text NOT NULL DEFAULT '';
